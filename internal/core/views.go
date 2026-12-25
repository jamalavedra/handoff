package core

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ViewFilter keeps the tasks matching every kind that has a pick; within a kind, any pick matches.
type ViewFilter struct {
	Status   []string            `json:"status,omitempty"`
	Priority []int               `json:"priority,omitempty"`
	Due      []string            `json:"due,omitempty"`
	Props    map[string][]string `json:"props,omitempty" jsonschema:"picked values by property id; an empty string is not set"`
}

// ViewConfig is how a view shows its tasks.
type ViewConfig struct {
	Layout   string     `json:"layout" jsonschema:"list, board or table"`
	GroupBy  string     `json:"group_by,omitempty" jsonschema:"status, due, or a property id; a date property's id takes :day, :week or :month"`
	Sort     string     `json:"sort,omitempty"`
	Filter   ViewFilter `json:"filter"`
	Visible  []string   `json:"visible" jsonschema:"the properties shown, in order; null shows the layout's own"`
	Columns  []string   `json:"columns,omitempty" jsonschema:"the board's columns, in order"`
	ShowDone bool       `json:"show_done,omitempty"`
}

type ViewOut struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	ProjectID string     `json:"project_id,omitempty" jsonschema:"empty for a page of your own tasks"`
	Shared    bool       `json:"shared" jsonschema:"everyone in the project has it; otherwise it's only yours"`
	Page      bool       `json:"page,omitempty" jsonschema:"it's a page in your sidebar, not one of the project's views"`
	Config    ViewConfig `json:"config"`
}

type ListViewsIn struct {
	Project string `json:"project,omitempty" jsonschema:"project id or name; omit for all"`
}

type ListViewsOut struct {
	Views []ViewOut `json:"views"`
}

type SaveViewIn struct {
	ID      string      `json:"id,omitempty" jsonschema:"the view to change; omit to make a new one"`
	Project string      `json:"project,omitempty" jsonschema:"for a new view: project id or name"`
	Page    bool        `json:"page,omitempty" jsonschema:"for a new view: make it a page in your sidebar; without a project, it shows your own tasks"`
	Name    *string     `json:"name,omitempty"`
	Shared  *bool       `json:"shared,omitempty" jsonschema:"true saves it for everyone in the project"`
	Config  *ViewConfig `json:"config,omitempty"`
}

type ViewIDIn struct {
	ID string `json:"id"`
}

type DeleteViewOut struct {
	Deleted bool `json:"deleted"`
}

const (
	maxViews       = 100 // per project and owner
	viewConfigSize = 20000
)

var (
	viewSorts = []string{"", "manual", "title", "status", "due", "created", "updated"}
	dueRanges = []string{"overdue", "today", "tomorrow", "this_week", "next_week", "none"}
)

func (v *ViewConfig) check() error {
	if v.Layout == "" {
		v.Layout = "list"
	}
	if !slices.Contains([]string{"list", "board", "table"}, v.Layout) {
		return errf(ErrInvalid, "layout must be list, board or table")
	}
	if !slices.Contains(viewSorts, v.Sort) {
		return errf(ErrInvalid, "unknown sort %q", v.Sort)
	}
	for _, s := range v.Filter.Status {
		if !slices.Contains(Statuses, s) {
			return errf(ErrInvalid, "unknown status %q", s)
		}
	}
	for _, p := range v.Filter.Priority {
		if p < 0 || p > 4 {
			return errf(ErrInvalid, "priority must be 0-4")
		}
	}
	for _, d := range v.Filter.Due {
		if !slices.Contains(dueRanges, d) {
			return errf(ErrInvalid, "due must be one of %s", strings.Join(dueRanges, ", "))
		}
	}
	if b, _ := json.Marshal(v); len(b) > viewConfigSize {
		return errf(ErrInvalid, "this view is too large to save")
	}
	return nil
}

// myViews are the views the caller has: a project they see, and shared or their own.
const myViews = `SELECT v.id::text, v.name, coalesce(v.project_id::text, ''), v.owner_id IS NULL, v.page, v.layout, v.group_by, v.sort, v.filter, v.visible, v.columns, v.show_done
	FROM views v WHERE (v.project_id IS NULL OR v.project_id = ANY($1::uuid[])) AND (v.owner_id IS NULL OR v.owner_id = $2)`

func scanView(row pgx.Row) (ViewOut, error) {
	var v ViewOut
	g := &v.Config
	err := row.Scan(&v.ID, &v.Name, &v.ProjectID, &v.Shared, &v.Page, &g.Layout, &g.GroupBy, &g.Sort, &g.Filter, &g.Visible, &g.Columns, &g.ShowDone)
	return v, err
}

// getView loads one of the caller's views, locked for changing it.
func (c *call) getView(id string) (ViewOut, error) {
	v, err := scanView(c.tx.QueryRow(c.ctx, myViews+` AND v.id::text = $3 FOR UPDATE`, c.visible, c.p.Member.ID, strings.TrimSpace(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, errf(ErrNotFound, "no view %q (or you can't see it)", id)
	}
	return v, err
}

func (s *Service) ListViews(ctx context.Context, p *Principal, in ListViewsIn) (ListViewsOut, error) {
	out := ListViewsOut{Views: []ViewOut{}}
	err := s.run(ctx, p, func(c *call) error {
		where, args := "", []any{c.visible, p.Member.ID}
		if in.Project != "" {
			pr, err := c.resolveProject(in.Project)
			if err != nil {
				return err
			}
			where, args = " AND v.project_id = $3", append(args, pr.ID)
		}
		rows, err := c.tx.Query(c.ctx, myViews+where+` ORDER BY v.position, v.created_at`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v, err := scanView(rows)
			if err != nil {
				return err
			}
			out.Views = append(out.Views, v)
		}
		return rows.Err()
	})
	return out, err
}

// SaveView makes a view or changes one. A new one is the caller's own unless shared; sharing a view
// gives it to everyone in the project for good, as taking it back would take it from them.
func (s *Service) SaveView(ctx context.Context, p *Principal, in SaveViewIn) (ViewOut, error) {
	var out ViewOut
	err := s.run(ctx, p, func(c *call) error {
		if err := c.requirePerson("views"); err != nil {
			return err
		}
		var v ViewOut
		var err error
		if in.ID != "" {
			if v, err = c.getView(in.ID); err != nil {
				return err
			}
			if v.Shared && in.Shared != nil && !*in.Shared {
				return errf(ErrInvalid, "everyone has this view; save yours as a new one instead")
			}
		} else {
			v.Page = in.Page
			if in.Name == nil || (strings.TrimSpace(in.Project) == "" && !v.Page) {
				return errf(ErrInvalid, "a new view needs a project and a name")
			}
			if strings.TrimSpace(in.Project) != "" {
				pr, err := c.resolveProject(in.Project)
				if err != nil {
					return err
				}
				v.ProjectID = pr.ID
			}
		}
		if v.Page && in.Shared != nil && *in.Shared {
			return errf(ErrInvalid, "a page is your own; save a view of the project to share it")
		}
		if in.Name != nil {
			if v.Name, err = cleanName("a view's", *in.Name); err != nil {
				return err
			}
		}
		if in.Config != nil {
			v.Config = *in.Config
		}
		if err := v.Config.check(); err != nil {
			return err
		}
		v.Shared = v.Shared || (in.Shared != nil && *in.Shared)
		var owner *string
		if !v.Shared {
			owner = &p.Member.ID
		}
		g := v.Config
		if v.ID == "" {
			var project *string
			if v.ProjectID != "" {
				project = &v.ProjectID
			}
			var n int
			if err := c.tx.QueryRow(c.ctx, `SELECT count(*) FROM views WHERE project_id IS NOT DISTINCT FROM $1 AND owner_id IS NOT DISTINCT FROM $2`, project, owner).Scan(&n); err != nil {
				return err
			}
			if n >= maxViews {
				return errf(ErrInvalid, "you can have at most %d of these", maxViews)
			}
			err = c.tx.QueryRow(c.ctx, `INSERT INTO views (org_id, project_id, owner_id, name, layout, group_by, sort, filter, visible, columns, show_done, position, page)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id::text`,
				p.Org.ID, project, owner, v.Name, g.Layout, g.GroupBy, g.Sort, g.Filter, g.Visible, nonNil(g.Columns), g.ShowDone, n, v.Page).Scan(&v.ID)
		} else {
			_, err = c.tx.Exec(c.ctx, `UPDATE views SET owner_id = $2, name = $3, layout = $4, group_by = $5, sort = $6, filter = $7, visible = $8, columns = $9, show_done = $10 WHERE id = $1`,
				v.ID, owner, v.Name, g.Layout, g.GroupBy, g.Sort, g.Filter, g.Visible, nonNil(g.Columns), g.ShowDone)
		}
		if err != nil {
			return err
		}
		out = v
		return c.viewChanged(v)
	})
	return out, err
}

func (s *Service) DeleteView(ctx context.Context, p *Principal, in ViewIDIn) (DeleteViewOut, error) {
	err := s.run(ctx, p, func(c *call) error {
		if err := c.requirePerson("views"); err != nil {
			return err
		}
		v, err := c.getView(in.ID)
		if err != nil {
			return err
		}
		if _, err := c.tx.Exec(c.ctx, `DELETE FROM views WHERE id = $1`, v.ID); err != nil {
			return err
		}
		return c.viewChanged(v)
	})
	return DeleteViewOut{Deleted: err == nil}, err
}

// viewChanged puts a shared view's change in the history, which also refreshes open screens. Someone's
// own views are nobody else's business.
func (c *call) viewChanged(v ViewOut) error {
	if !v.Shared {
		return nil
	}
	return c.event("", "project_changed", map[string]any{"project_id": v.ProjectID, "view": v.Name})
}
