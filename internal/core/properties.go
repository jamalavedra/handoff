package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/db"
)

// PropertyTypes are what a project's own property can hold.
var PropertyTypes = []string{"select", "multi_select", "person", "date", "text", "number"}

const (
	maxProperties   = 30
	maxOptions      = 100
	propNameChars   = 60
	propTextChars   = 2000
	propFilterItems = 50
)

// Props are a task's values for its project's own properties: by property name as callers see them, by
// property id as stored.
type Props = map[string]any

type PropertyOut struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type" jsonschema:"select, multi_select, person, date, text or number"`
	Options []string `json:"options,omitempty" jsonschema:"what a select or multi_select can be"`
}

// PropChange is one property an update changed, as history keeps it: raw values, null when unset.
type PropChange struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

// loadProps reads the workspace's property definitions, once per call.
func (c *call) loadProps() error {
	if c.props != nil {
		return nil
	}
	rows, err := c.tx.Query(c.ctx, `SELECT project_id::text, id::text, name, type, options FROM property_defs ORDER BY position, created_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	props := map[string][]PropertyOut{}
	for rows.Next() {
		var project string
		var d PropertyOut
		if err := rows.Scan(&project, &d.ID, &d.Name, &d.Type, &d.Options); err != nil {
			return err
		}
		props[project] = append(props[project], d)
	}
	c.props = props
	return rows.Err()
}

// propsOut is a task's values by property name, a person as who they are. Values of properties its
// project doesn't have (it was moved) stay out. queryTasks has loaded the definitions.
func (c *call) propsOut(r *taskRow) map[string]any {
	var out map[string]any
	for _, d := range c.props[r.ProjectID] {
		v, ok := r.Props[d.ID]
		if !ok {
			continue
		}
		if id, isID := v.(string); isID && d.Type == "person" {
			v = c.ref(id)
		}
		if out == nil {
			out = map[string]any{}
		}
		out[d.Name] = v
	}
	return out
}

// property finds one of a project's properties by id or name.
func (c *call) property(projectID, key string) (*PropertyOut, error) {
	if err := c.loadProps(); err != nil {
		return nil, err
	}
	names := []string{}
	for _, d := range c.props[projectID] {
		if key = strings.TrimSpace(key); d.ID == key || strings.EqualFold(d.Name, key) {
			return &d, nil
		}
		names = append(names, d.Name)
	}
	has := "it has none"
	if len(names) > 0 {
		has = "it has " + strings.Join(names, ", ")
	}
	return nil, errf(ErrInvalid, "%s has no property %q; %s", c.projects[projectID].Name, key, has)
}

// propIn checks a value against its property and returns it as stored; nil means unset.
func (c *call) propIn(d *PropertyOut, v any) (any, error) {
	if s, ok := v.(string); ok {
		if s = strings.TrimSpace(s); s == "" {
			return nil, nil
		}
		v = s
	}
	if v == nil {
		return nil, nil
	}
	option := func(v any) (string, error) {
		s, _ := v.(string)
		if i := slices.IndexFunc(d.Options, func(o string) bool { return strings.EqualFold(o, strings.TrimSpace(s)) }); i >= 0 {
			return d.Options[i], nil
		}
		return "", errf(ErrInvalid, "%s can't be %v; its options are: %s", d.Name, v, strings.Join(d.Options, ", "))
	}
	s, isText := v.(string)
	switch d.Type {
	case "select":
		return option(v)
	case "multi_select":
		vs, ok := v.([]any)
		if !ok {
			vs = []any{v}
		}
		// []any, as it comes back from the database, so old and new values compare.
		out := []any{}
		for _, x := range vs {
			o, err := option(x)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(out, any(o)) {
				out = append(out, o)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	case "person":
		if !isText {
			return nil, errf(ErrInvalid, "%s must be a member: 'me', a name, email or id", d.Name)
		}
		// In the assistant, "me" is the person it helps, not the agent it acts as.
		if c.p.Via == ViaAssistant && strings.EqualFold(s, "me") {
			s = "owner"
		}
		m, err := c.resolveMember(s)
		if err != nil {
			return nil, err
		}
		return m.ID, nil
	case "date":
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, errf(ErrInvalid, "%s must be a date, YYYY-MM-DD", d.Name)
		}
		return s, nil
	case "number":
		if n, ok := v.(float64); ok {
			return n, nil
		}
		return nil, errf(ErrInvalid, "%s must be a number", d.Name)
	default:
		if !isText || len([]rune(s)) > propTextChars {
			return nil, errf(ErrInvalid, "%s must be text of at most %d characters", d.Name, propTextChars)
		}
		return s, nil
	}
}

// propsIn checks values given by property name or id for a task in the project, and returns the
// properties set and their stored values, in the project's order.
func (c *call) propsIn(projectID string, in map[string]any) ([]PropertyOut, map[string]any, error) {
	vals := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(in)) {
		d, err := c.property(projectID, k)
		if err != nil {
			return nil, nil, err
		}
		if vals[d.ID], err = c.propIn(d, in[k]); err != nil {
			return nil, nil, err
		}
	}
	defs := []PropertyOut{}
	for _, d := range c.props[projectID] {
		if _, ok := vals[d.ID]; ok {
			defs = append(defs, d)
		}
	}
	return defs, vals, nil
}

// setProps applies values to a task's props, and says what really changed.
func (c *call) setProps(r *taskRow, projectID string, in map[string]any) (map[string]any, []PropChange, error) {
	defs, vals, err := c.propsIn(projectID, in)
	if err != nil {
		return nil, nil, err
	}
	next := maps.Clone(r.Props)
	if next == nil {
		next = map[string]any{}
	}
	var changes []PropChange
	for _, d := range defs {
		from, to := r.Props[d.ID], vals[d.ID]
		if to == nil {
			delete(next, d.ID)
		} else {
			next[d.ID] = to
		}
		if !reflect.DeepEqual(from, to) {
			changes = append(changes, PropChange{ID: d.ID, Name: d.Name, Type: d.Type, From: from, To: to})
		}
	}
	return next, changes, nil
}

// revertProps is the update that puts back the property values an event changed, refusing when one
// changed again since.
func (c *call) revertProps(r *taskRow, d map[string]any) (map[string]any, error) {
	list, _ := d["props"].([]any)
	// A change that also moved the task set values of the project it went to: they stay there, unseen.
	if _, moved := d["from_project_id"]; moved || len(list) == 0 {
		return nil, nil
	}
	in := map[string]any{}
	for _, x := range list {
		ch, _ := x.(map[string]any)
		id, _ := ch["id"].(string)
		if _, err := c.property(r.ProjectID, id); err != nil {
			return nil, errf(ErrConflict, "the task's project no longer has the property %v", ch["name"])
		}
		if !sameJSON(r.Props[id], ch["to"]) {
			return nil, errf(ErrConflict, "%v changed again since this change", ch["name"])
		}
		in[id] = ch["from"]
	}
	return in, nil
}

// propsFilter matches tasks by a project's properties. Each may be one value or a list (any of them);
// null or "" matches tasks where it isn't set, and text matches anywhere in the value.
func (c *call) propsFilter(projectID string, in map[string]any, n int) (string, []any, error) {
	where, args := "", []any{}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", n+len(args))
	}
	for _, k := range slices.Sorted(maps.Keys(in)) {
		d, err := c.property(projectID, k)
		if err != nil {
			return "", nil, err
		}
		vs, ok := in[k].([]any)
		if !ok {
			vs = []any{in[k]}
		}
		if len(vs) == 0 || len(vs) > propFilterItems {
			return "", nil, errf(ErrInvalid, "filter %s by 1 to %d values", d.Name, propFilterItems)
		}
		or := []string{}
		for _, v := range vs {
			v, err := c.propIn(d, v)
			if err != nil {
				return "", nil, err
			}
			switch {
			case v == nil:
				or = append(or, "NOT t.props ? "+arg(d.ID))
			case d.Type == "text":
				or = append(or, "strpos(lower(t.props->>"+arg(d.ID)+"), lower("+arg(v)+")) > 0")
			default:
				or = append(or, "t.props @> "+arg(map[string]any{d.ID: v})+"::jsonb")
			}
		}
		where += " AND (" + strings.Join(or, " OR ") + ")"
	}
	return where, args, nil
}

// propsNote describes, for the triage model, the properties of the project a task is in and of those
// it could go to. Empty when no project has any.
func propsNote(t triageTask, projects []ProjectOut) string {
	var b strings.Builder
	for _, p := range projects {
		if len(p.Properties) == 0 || (p.ID != t.ProjectID && t.Project != DefaultProject) {
			continue
		}
		fmt.Fprintf(&b, "- %s:", p.Name)
		for i, d := range p.Properties {
			if i > 0 {
				b.WriteString(";")
			}
			fmt.Fprintf(&b, " %s (%s", d.Name, strings.ReplaceAll(d.Type, "_", " "))
			if hasOptions(d.Type) {
				fmt.Fprintf(&b, ", one of: %s", strings.Join(d.Options, ", "))
			}
			b.WriteString(")")
		}
		b.WriteString("\n")
	}
	if b.Len() == 0 {
		return ""
	}
	note := "\nThe task is in the project " + t.Project + ". Projects with properties of their own:\n" + b.String() +
		`Add "props": {name: value} to your JSON for the properties of the task's project (or the one you move it to) that the text clearly gives: ` +
		"an option exactly as listed (a list of them for multi select), a member's name, a date as YYYY-MM-DD, a number, or text. Leave out the rest; never guess.\n"
	if len(t.Props) > 0 {
		note += "Already set, leave these out: " + strings.Join(slices.Sorted(maps.Keys(t.Props)), ", ") + ".\n"
	}
	return note
}

// inferProps keeps the values the triage model gave that are valid for the project and that nobody has
// set, in a form for the note on what it changed.
func (c *call) inferProps(r *taskRow, projectID string, in map[string]any) (map[string]any, []string) {
	props, said := map[string]any{}, []string{}
	for _, k := range slices.Sorted(maps.Keys(in)) {
		d, err := c.property(projectID, k)
		if err != nil || r.Props[d.ID] != nil {
			continue
		}
		v, err := c.propIn(d, in[k])
		if err != nil || v == nil {
			continue
		}
		props[d.ID] = v
		show := fmt.Sprint(v)
		if vs, ok := v.([]any); ok {
			show = strings.Trim(fmt.Sprintln(vs...), "\n")
		}
		if d.Type == "person" {
			show = c.ref(show).Name
		}
		said = append(said, "set "+d.Name+" to "+clip(show, 60))
	}
	return props, said
}

// ---- tools ----

type CreatePropertyIn struct {
	Project string   `json:"project" jsonschema:"project id or name"`
	Name    string   `json:"name"`
	Type    string   `json:"type" jsonschema:"select, multi_select, person, date, text or number"`
	Options []string `json:"options,omitempty" jsonschema:"for select and multi_select"`
}

type UpdatePropertyIn struct {
	ID        string   `json:"id"`
	Name      *string  `json:"name,omitempty"`
	Options   []string `json:"options,omitempty" jsonschema:"replaces the options, in this order; one that tasks still use can't be left out"`
	AddOption string   `json:"add_option,omitempty" jsonschema:"adds one option at the end, unless it's there"`
	Position  *int     `json:"position,omitempty" jsonschema:"where it goes among the project's properties, from 0"`
}

type PropertyIDIn struct {
	ID string `json:"id"`
}

type PropertiesOut struct {
	Properties []PropertyOut `json:"properties"`
}

func (c *call) requirePerson(what string) error {
	if c.p.Member.IsAgent() {
		return errf(ErrForbidden, "only people can change %s", what)
	}
	return nil
}

func cleanName(what, s string) (string, error) {
	s = oneLine(s)
	if s == "" || len([]rune(s)) > propNameChars {
		return "", errf(ErrInvalid, "%s name must be 1-%d characters", what, propNameChars)
	}
	return s, nil
}

func cleanOptions(in []string) ([]string, error) {
	out := []string{}
	for _, o := range in {
		if o = oneLine(o); o == "" || slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, o) }) {
			continue
		}
		if len([]rune(o)) > propNameChars {
			return nil, errf(ErrInvalid, "an option can have at most %d characters", propNameChars)
		}
		out = append(out, o)
	}
	if len(out) > maxOptions {
		return nil, errf(ErrInvalid, "a property can have at most %d options", maxOptions)
	}
	return out, nil
}

func hasOptions(typ string) bool { return typ == "select" || typ == "multi_select" }

// propertiesChanged records the change (which also refreshes open screens) and returns the project's
// properties as they are now.
func (c *call) propertiesChanged(projectID string, data map[string]any, out *PropertiesOut) error {
	data["project_id"] = projectID
	if err := c.event("", "project_changed", data); err != nil {
		return err
	}
	c.props = nil
	err := c.loadProps()
	out.Properties = append([]PropertyOut{}, c.props[projectID]...)
	return err
}

func (s *Service) CreateProperty(ctx context.Context, p *Principal, in CreatePropertyIn) (PropertiesOut, error) {
	out := PropertiesOut{Properties: []PropertyOut{}}
	err := s.run(ctx, p, func(c *call) error {
		if err := c.requirePerson("a project's properties"); err != nil {
			return err
		}
		if strings.TrimSpace(in.Project) == "" {
			return errf(ErrInvalid, "project is required")
		}
		pr, err := c.resolveProject(in.Project)
		if err != nil {
			return err
		}
		name, err := cleanName("a property's", in.Name)
		if err != nil {
			return err
		}
		if !slices.Contains(PropertyTypes, in.Type) {
			return errf(ErrInvalid, "type must be one of %s", strings.Join(PropertyTypes, ", "))
		}
		opts, err := cleanOptions(in.Options)
		if err != nil {
			return err
		}
		if len(opts) > 0 && !hasOptions(in.Type) {
			return errf(ErrInvalid, "only a select or multi_select has options")
		}
		if err := c.loadProps(); err != nil {
			return err
		}
		if len(c.props[pr.ID]) >= maxProperties {
			return errf(ErrInvalid, "a project can have at most %d properties", maxProperties)
		}
		_, err = c.tx.Exec(c.ctx, `INSERT INTO property_defs (org_id, project_id, name, type, options, position)
			VALUES ($1, $2, $3, $4, $5, (SELECT coalesce(max(position) + 1, 0) FROM property_defs WHERE project_id = $2))`,
			p.Org.ID, pr.ID, name, in.Type, opts)
		if db.IsUniqueViolation(err) {
			return errf(ErrConflict, "%s already has a property called %q", pr.Name, name)
		}
		if err != nil {
			return err
		}
		return c.propertiesChanged(pr.ID, map[string]any{"property": name, "added": true}, &out)
	})
	return out, err
}

// lockProperty loads a property of a project the caller sees, for changing it.
func (c *call) lockProperty(id string) (string, *PropertyOut, error) {
	if err := c.requirePerson("a project's properties"); err != nil {
		return "", nil, err
	}
	var project string
	d := &PropertyOut{}
	err := c.tx.QueryRow(c.ctx, `SELECT project_id::text, id::text, name, type, options FROM property_defs WHERE id::text = $1 FOR UPDATE`, strings.TrimSpace(id)).
		Scan(&project, &d.ID, &d.Name, &d.Type, &d.Options)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.canSeeProject(project)) {
		return "", nil, errf(ErrNotFound, "no property %q (or you can't see it)", id)
	}
	return project, d, err
}

func (s *Service) UpdateProperty(ctx context.Context, p *Principal, in UpdatePropertyIn) (PropertiesOut, error) {
	out := PropertiesOut{Properties: []PropertyOut{}}
	err := s.run(ctx, p, func(c *call) error {
		project, d, err := c.lockProperty(in.ID)
		if err != nil {
			return err
		}
		data := map[string]any{"property": d.Name}
		name := d.Name
		if in.Name != nil {
			if name, err = cleanName("a property's", *in.Name); err != nil {
				return err
			}
			data["property"], data["from_property"] = name, d.Name
		}
		opts := d.Options
		if in.Options != nil || in.AddOption != "" {
			if !hasOptions(d.Type) {
				return errf(ErrInvalid, "only a select or multi_select has options")
			}
			if in.Options != nil {
				opts = in.Options
			}
			if opts, err = cleanOptions(append(slices.Clone(opts), in.AddOption)); err != nil {
				return err
			}
			for _, o := range d.Options {
				if slices.Contains(opts, o) {
					continue
				}
				var n int
				// @> on an array matches a multi_select holding the option among others.
				if err := c.tx.QueryRow(c.ctx, `SELECT count(*) FROM tasks WHERE project_id = $1 AND deleted_at IS NULL AND (props @> $2::jsonb OR props @> $3::jsonb)`,
					project, map[string]any{d.ID: o}, map[string]any{d.ID: []string{o}}).Scan(&n); err != nil {
					return err
				}
				if n > 0 {
					return errf(ErrConflict, "%d tasks still have %s “%s”; change them first", n, d.Name, o)
				}
			}
			data["options"] = opts
		}
		_, err = c.tx.Exec(c.ctx, `UPDATE property_defs SET name = $2, options = $3 WHERE id = $1`, d.ID, name, opts)
		if db.IsUniqueViolation(err) {
			return errf(ErrConflict, "the project already has a property called %q", name)
		}
		if err != nil {
			return err
		}
		if in.Position != nil {
			if err := c.loadProps(); err != nil {
				return err
			}
			ids := []string{}
			for _, x := range c.props[project] {
				if x.ID != d.ID {
					ids = append(ids, x.ID)
				}
			}
			ids = slices.Insert(ids, min(max(*in.Position, 0), len(ids)), d.ID)
			if _, err := c.tx.Exec(c.ctx, `UPDATE property_defs d SET position = o.n FROM unnest($1::uuid[]) WITH ORDINALITY o(id, n) WHERE d.id = o.id`, ids); err != nil {
				return err
			}
		}
		return c.propertiesChanged(project, data, &out)
	})
	return out, err
}

func (s *Service) DeleteProperty(ctx context.Context, p *Principal, in PropertyIDIn) (PropertiesOut, error) {
	out := PropertiesOut{Properties: []PropertyOut{}}
	err := s.run(ctx, p, func(c *call) error {
		project, d, err := c.lockProperty(in.ID)
		if err != nil {
			return err
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE tasks SET props = props - $1 WHERE props ? $1`, d.ID); err != nil {
			return err
		}
		if _, err := c.tx.Exec(c.ctx, `DELETE FROM property_defs WHERE id = $1`, d.ID); err != nil {
			return err
		}
		return c.propertiesChanged(project, map[string]any{"property": d.Name, "removed": true}, &out)
	})
	return out, err
}
