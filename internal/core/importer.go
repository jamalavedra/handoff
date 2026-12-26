package core

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Import brings the tasks of a file into a project, once: the first call only says what would be made, and
// importing the same file into the same project again adds only what wasn't there yet.

const (
	importSection = "Section"
	importSample  = 200 // tasks a preview lists
)

type ImportIn struct {
	File       string // its name, which names a new project
	Data       []byte
	Project    string // an existing project's id or name, or the new one's name; empty takes the file's
	Visibility string // of a new project
	Apply      bool
}

type ImportTaskOut struct {
	Title   string   `json:"title"`
	Section string   `json:"section,omitempty"`
	Due     string   `json:"due,omitempty"`
	Repeat  string   `json:"repeat,omitempty"`
	Labels  []string `json:"labels"`
	Status  string   `json:"status"`
	Todos   int      `json:"todos,omitempty"`
	Exists  bool     `json:"exists,omitempty"`
}

type ImportOut struct {
	Project    string          `json:"project"`
	ProjectID  string          `json:"project_id,omitempty"` // empty while it would be a new one
	New        int             `json:"new"`                  // tasks made, or that would be
	Existed    int             `json:"existed"`              // tasks already there, left as they are
	Open       int             `json:"open"`
	Done       int             `json:"done"`
	Archived   int             `json:"archived"`
	Dated      int             `json:"dated"`
	Sections   []string        `json:"sections"`
	Labels     []string        `json:"labels"`
	Notes      []string        `json:"notes"`
	Tasks      []ImportTaskOut `json:"tasks"` // the first ones
	Applied    bool            `json:"applied"`
	NewProject bool            `json:"new_project"`
}

func (s *Service) Import(ctx context.Context, p *Principal, in ImportIn) (ImportOut, error) {
	out := ImportOut{Sections: []string{}, Labels: []string{}, Notes: []string{}, Tasks: []ImportTaskOut{}, Applied: in.Apply}
	if p.IsGuest() {
		return out, ErrGuest
	}
	if p.Member.IsAgent() {
		return out, errf(ErrForbidden, "only people can import a file")
	}
	pl, err := parseImport(in.File, in.Data, p.Member.now())
	if err != nil {
		return out, err
	}
	out.Notes = append(out.Notes, pl.notes...)
	err = s.run(ctx, p, func(c *call) error {
		name := strings.TrimSpace(in.Project)
		if name == "" {
			name = pl.name
		}
		pr, err := c.resolveProject(name)
		if err != nil && !IsCode(err, ErrNotFound) {
			return err
		}
		out.Project, out.NewProject = name, pr == nil
		if pr == nil && in.Apply {
			vis := in.Visibility
			if vis == "" {
				vis = "private"
			}
			id, err := c.createProject(CreateProjectIn{Name: name, Visibility: vis})
			if err != nil {
				return err
			}
			pr = c.projects[id]
		}
		if pr != nil {
			out.Project, out.ProjectID = pr.Name, pr.ID
			// Two imports at once take turns, so they can't both make the same task.
			if _, err := c.tx.Exec(c.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('import:' || $1, 0))`, pr.ID); err != nil {
				return err
			}
		}
		had, err := c.imported(out.ProjectID)
		if err != nil {
			return err
		}
		out.summarize(pl, had)
		if !in.Apply {
			return nil
		}
		if err := c.importSections(pr.ID, out.Sections, out.NewProject); err != nil {
			return err
		}
		ids := make([]string, len(pl.tasks))
		for i, t := range pl.tasks {
			if ids[i] = had[t.key]; ids[i] != "" {
				continue
			}
			if ids[i], err = c.importTask(pr.ID, t, ids, out.NewProject); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func importID(project, key string) string { return "import:" + project + ":" + key }

// imported is the tasks a project already has from imports, by key: the finished, moved and deleted too.
func (c *call) imported(project string) (map[string]string, error) {
	had := map[string]string{}
	if project == "" {
		return had, nil
	}
	prefix := importID(project, "")
	rows, err := c.tx.Query(c.ctx, `SELECT id, substr(external_id, length($1) + 1) FROM tasks WHERE starts_with(external_id, $1)`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		had[key] = id
	}
	return had, rows.Err()
}

func (o *ImportOut) summarize(pl *importPlan, had map[string]string) {
	for _, t := range pl.tasks {
		_, exists := had[t.key]
		if len(o.Tasks) < importSample {
			o.Tasks = append(o.Tasks, ImportTaskOut{Title: t.title, Section: t.section, Due: t.due, Repeat: t.repeat, Labels: nonNil(t.labels), Status: t.status, Todos: len(t.todos), Exists: exists})
		}
		if exists {
			o.Existed++
			continue
		}
		o.New++
		switch t.status {
		case "done":
			o.Done++
		case "cancelled":
			o.Archived++
		default:
			o.Open++
		}
		if t.due != "" {
			o.Dated++
		}
		if t.section != "" && !slices.ContainsFunc(o.Sections, func(s string) bool { return strings.EqualFold(s, t.section) }) {
			o.Sections = append(o.Sections, t.section)
		}
		for _, l := range t.labels {
			if !slices.Contains(o.Labels, l) {
				o.Labels = append(o.Labels, l)
			}
		}
	}
}

// importSections makes sure the project's Section property has these options.
func (c *call) importSections(project string, sections []string, fresh bool) error {
	if len(sections) == 0 {
		return nil
	}
	if fresh {
		opts, err := cleanOptions(sections)
		if err != nil {
			return err
		}
		return c.addBoard(project, importSection, opts)
	}
	if err := c.loadProps(); err != nil {
		return err
	}
	i := slices.IndexFunc(c.props[project], func(d PropertyOut) bool { return strings.EqualFold(d.Name, importSection) })
	have := []string{}
	if i >= 0 {
		if c.props[project][i].Type != "select" {
			return errf(ErrInvalid, "%s already has a property called %s that isn't a select; rename it first", c.projects[project].Name, importSection)
		}
		have = c.props[project][i].Options
	}
	opts, err := cleanOptions(append(slices.Clone(have), sections...))
	if err != nil || (i >= 0 && len(opts) == len(have)) {
		return err
	}
	if i >= 0 {
		_, err = c.tx.Exec(c.ctx, `UPDATE property_defs SET options = $2 WHERE id = $1`, c.props[project][i].ID, opts)
	} else if len(c.props[project]) >= maxProperties {
		return errf(ErrInvalid, "a project can have at most %d properties", maxProperties)
	} else {
		_, err = c.tx.Exec(c.ctx, `INSERT INTO property_defs (org_id, project_id, name, type, options, position)
			VALUES ($1, $2, $3, 'select', $4, (SELECT coalesce(max(position) + 1, 0) FROM property_defs WHERE project_id = $2))`, c.p.Org.ID, project, importSection, opts)
	}
	if err != nil {
		return err
	}
	return c.propertiesChanged(project, map[string]any{"property": importSection, "options": opts}, &PropertiesOut{})
}

func (c *call) importTask(project string, t *importTask, ids []string, mine bool) (string, error) {
	nt := NewTask{Title: t.title, Body: t.body, Project: project, Due: t.due, Labels: t.labels, Priority: t.priority, ExternalID: importID(project, t.key)}
	if t.section != "" {
		nt.Props = Props{importSection: t.section}
	}
	if t.status == "open" || t.status == "in_progress" {
		nt.Repeat = t.repeat
		if mine { // a list they bring for themselves
			nt.Assignee = c.p.Member.ID
		}
	}
	if t.parent >= 0 {
		if _, err := c.getTask(ids[t.parent], false, false); err == nil { // it may be in the trash since
			nt.Parent = ids[t.parent]
		}
	}
	// What doesn't fit in the todos stays in the text.
	todos := t.todos
	if len(todos) > maxTodos {
		for _, td := range todos[maxTodos:] {
			nt.Body += "\n- " + oneLine(cleanText(td.text))
		}
		todos = todos[:maxTodos]
	}
	id, _, err := c.createOne(nt)
	if err != nil {
		return "", err
	}
	n := 0
	for _, td := range todos {
		if text := cleanTodo(cleanText(td.text), todoTextChars); text != "" {
			if _, err := c.tx.Exec(c.ctx, `INSERT INTO task_todos (org_id, task_id, position, text, done) VALUES ($1, $2, $3, $4, $5)`, c.p.Org.ID, id, n, text, td.done); err != nil {
				return "", err
			}
			n++
		}
	}
	switch t.status {
	case "in_progress":
		_, err = c.updateTask(UpdateTaskIn{ID: id, Status: t.status})
	case "done", "cancelled":
		if err = c.closeTask(CloseTaskIn{ID: id, Status: t.status}, &CloseTaskOut{}); err == nil && t.closed != nil && t.closed.Before(time.Now()) {
			_, err = c.tx.Exec(c.ctx, `UPDATE tasks SET closed_at = $2 WHERE id = $1`, id, *t.closed)
		}
	}
	return id, err
}
