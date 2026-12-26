package core

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/db"
)

type Project struct {
	ID          string
	Name        string
	Description string
	Emoji       string
	Visibility  string
	ArchivedAt  *time.Time
	createdBy   string
	memberIDs   []string
	privateTo   string // the one person who sees it, if it's theirs alone
}

type ProjectOut struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Emoji       string   `json:"emoji,omitempty"`
	Visibility  string   `json:"visibility"`
	Members     []string `json:"members,omitempty"`
	OpenTasks   int      `json:"open_tasks"`
	Personal    bool     `json:"personal,omitempty" jsonschema:"only you see it, not even admins do"`

	// Properties are the fields of its own that the project's tasks carry.
	Properties []PropertyOut `json:"properties,omitempty" jsonschema:"the project's own properties, which its tasks carry in props"`
}

func listProjects(ctx context.Context, tx pgx.Tx) ([]*Project, error) {
	rows, err := tx.Query(ctx, `SELECT p.id, p.name, p.description, p.emoji, p.visibility, p.archived_at, coalesce(p.created_by::text, ''), coalesce(p.private_to::text, ''),
		coalesce(array_agg(pm.member_id::text) FILTER (WHERE pm.member_id IS NOT NULL), '{}')
		FROM projects p LEFT JOIN project_members pm ON pm.org_id = p.org_id AND pm.project_id = p.id
		GROUP BY p.id ORDER BY p.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Project
	for rows.Next() {
		p := &Project{}
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Emoji, &p.Visibility, &p.ArchivedAt, &p.createdBy, &p.privateTo, &p.memberIDs); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *call) projectOuts() ([]ProjectOut, error) {
	counts := map[string]int{}
	rows, err := c.tx.Query(c.ctx, `SELECT project_id::text, count(*) FROM tasks
		WHERE deleted_at IS NULL AND status NOT IN ('done', 'cancelled') GROUP BY project_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		counts[id] = n
	}
	rows.Close()
	if err := c.loadProps(); err != nil {
		return nil, err
	}
	out := []ProjectOut{}
	for _, id := range c.visible {
		p := c.projects[id]
		po := ProjectOut{ID: p.ID, Name: p.Name, Description: p.Description, Emoji: p.Emoji, Visibility: p.Visibility, OpenTasks: counts[p.ID], Personal: p.privateTo != "", Properties: c.props[p.ID]}
		if p.Visibility == "private" {
			for _, m := range p.memberIDs {
				if r := c.ref(m); r != nil {
					po.Members = append(po.Members, r.Name)
				}
			}
		}
		out = append(out, po)
	}
	return out, nil
}

// resolveProject accepts a project id or name; empty picks the default.
func (c *call) resolveProject(s string) (*Project, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		for _, id := range c.visible {
			if strings.EqualFold(c.projects[id].Name, DefaultProject) {
				return c.projects[id], nil
			}
		}
		if len(c.visible) > 0 {
			return c.projects[c.visible[0]], nil
		}
		return nil, errf(ErrForbidden, "no project is visible to you")
	}
	for _, id := range c.visible {
		p := c.projects[id]
		if p.ID == s || strings.EqualFold(p.Name, s) {
			return p, nil
		}
	}
	return nil, errf(ErrNotFound, "no project %q (or you can't see it)", s)
}

const DefaultProject = "Inbox"

type ListProjectsOut struct {
	Projects []ProjectOut `json:"projects"`
}

func (s *Service) ListProjects(ctx context.Context, p *Principal, _ struct{}) (ListProjectsOut, error) {
	var out ListProjectsOut
	err := s.run(ctx, p, func(c *call) error {
		var err error
		if !p.Member.IsAgent() {
			// People get them as their own sidebar lists them, so every picker follows it.
			if c.visible, err = c.sidebarOrder(); err != nil {
				return err
			}
		}
		out.Projects, err = c.projectOuts()
		return err
	})
	return out, err
}

type CreateProjectIn struct {
	Name        string   `json:"name" jsonschema:"project name, unique in the company"`
	Description string   `json:"description,omitempty"`
	Emoji       string   `json:"emoji,omitempty" jsonschema:"one emoji shown before the name"`
	Visibility  string   `json:"visibility,omitempty" jsonschema:"company (default) or private"`
	Members     []string `json:"members,omitempty" jsonschema:"for private projects: member names, emails or ids"`
}

func (s *Service) CreateProject(ctx context.Context, p *Principal, in CreateProjectIn) (ProjectOut, error) {
	var out ProjectOut
	err := s.run(ctx, p, func(c *call) error {
		id, err := c.createProject(in)
		if err != nil {
			return err
		}
		outs, err := c.projectOuts()
		for _, po := range outs {
			if po.ID == id {
				out = po
			}
		}
		return err
	})
	return out, err
}

func (c *call) createProject(in CreateProjectIn) (string, error) {
	if c.p.Member.IsAgent() {
		return "", errf(ErrForbidden, "only people can create projects")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		return "", errf(ErrInvalid, "project name must be 1-80 characters")
	}
	emoji, err := cleanEmoji(in.Emoji)
	if err != nil {
		return "", err
	}
	vis := in.Visibility
	if vis == "" {
		vis = "company"
	}
	if vis != "company" && vis != "private" {
		return "", errf(ErrInvalid, "visibility must be company or private")
	}
	var id string
	err = c.tx.QueryRow(c.ctx, `INSERT INTO projects (org_id, name, description, emoji, visibility, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, c.p.Org.ID, name, in.Description, emoji, vis, c.p.Member.ID).Scan(&id)
	if db.IsUniqueViolation(err) {
		return "", errf(ErrConflict, "a project called %q already exists", name)
	}
	if err != nil {
		return "", err
	}
	ids := []string{c.p.Member.ID}
	for _, m := range in.Members {
		mm, err := c.resolveMember(m)
		if err != nil {
			return "", err
		}
		ids = append(ids, mm.ID)
	}
	if vis == "private" {
		for _, mid := range ids {
			if _, err := c.tx.Exec(c.ctx, `INSERT INTO project_members (org_id, project_id, member_id) VALUES ($1, $2, $3)
				ON CONFLICT DO NOTHING`, c.p.Org.ID, id, mid); err != nil {
				return "", err
			}
		}
	}
	if err := c.event("", "project_created", map[string]any{"project_id": id, "name": name, "visibility": vis}); err != nil {
		return "", err
	}
	if err := c.loadProjects(); err != nil {
		return "", err
	}
	return id, nil
}

// personalProject is the caller's project of that name that only they see, made on first use. The history
// everyone reads doesn't mention it.
func (c *call) personalProject(name, emoji string) (string, bool, error) {
	var id string
	err := c.tx.QueryRow(c.ctx, `INSERT INTO projects (org_id, name, emoji, visibility, created_by, private_to)
		VALUES ($1, $2, $3, 'private', $4, $4)
		ON CONFLICT (org_id, private_to, lower(name)) WHERE private_to IS NOT NULL DO NOTHING RETURNING id::text`,
		c.p.Org.ID, name, emoji, c.p.Member.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = c.tx.QueryRow(c.ctx, `SELECT id::text FROM projects WHERE private_to = $1 AND lower(name) = lower($2)`, c.p.Member.ID, name).Scan(&id)
		return id, false, err
	}
	if err != nil {
		return "", false, err
	}
	return id, true, c.loadProjects()
}

// cleanEmoji accepts "" or exactly one emoji, including flags, keycaps, skin tones and ZWJ sequences.
func cleanEmoji(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	bad := errf(ErrInvalid, "emoji must be a single emoji")
	if len(s) > 32 {
		return "", bad
	}
	keycap := strings.ContainsRune(s, 0x20E3)
	clusters, flags, joined := 0, 0, false
	for _, r := range s {
		switch {
		case r == 0x200D:
			joined = true
			continue
		case r == 0xFE0E || r == 0xFE0F || r == 0x20E3 || (r >= 0x1F3FB && r <= 0x1F3FF) || (r >= 0xE0020 && r <= 0xE007F):
			continue
		case r >= 0x1F1E6 && r <= 0x1F1FF:
			if flags%2 == 0 {
				clusters++
			}
			flags++
			joined = false
			continue
		case r < 0x80:
			if !keycap || !(r == '#' || r == '*' || (r >= '0' && r <= '9')) {
				return "", bad
			}
		case !unicode.Is(unicode.So, r):
			return "", bad
		}
		if !joined {
			clusters++
		}
		joined = false
	}
	if clusters != 1 || flags%2 != 0 {
		return "", bad
	}
	return s, nil
}

type UpdateProjectIn struct {
	Project     string  `json:"project" jsonschema:"project id or name"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Emoji       *string `json:"emoji,omitempty" jsonschema:"one emoji shown before the name; empty clears it"`
}

func (s *Service) UpdateProject(ctx context.Context, p *Principal, in UpdateProjectIn) (ProjectOut, error) {
	var out ProjectOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can change projects")
		}
		if strings.TrimSpace(in.Project) == "" {
			return errf(ErrInvalid, "project is required")
		}
		pr, err := c.resolveProject(in.Project)
		if err != nil {
			return err
		}
		var name, emoji *string
		changed := map[string]any{"project_id": pr.ID}
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" || len(n) > 80 {
				return errf(ErrInvalid, "project name must be 1-80 characters")
			}
			if n != pr.Name && strings.EqualFold(pr.Name, DefaultProject) {
				return errf(ErrInvalid, "%s is the default project and can't be renamed", DefaultProject)
			}
			name = &n
			changed["name"] = n
		}
		if in.Description != nil {
			changed["description"] = true
		}
		if in.Emoji != nil {
			e, err := cleanEmoji(*in.Emoji)
			if err != nil {
				return err
			}
			emoji = &e
			changed["emoji"] = e
		}
		// coalesce keeps fields this call didn't set, so concurrent edits of different fields both stick.
		_, err = c.tx.Exec(c.ctx, `UPDATE projects SET name = coalesce($2, name), description = coalesce($3, description),
			emoji = coalesce($4, emoji) WHERE id = $1`, pr.ID, name, in.Description, emoji)
		if db.IsUniqueViolation(err) {
			return errf(ErrConflict, "a project called %q already exists", *name)
		}
		if err != nil {
			return err
		}
		if err := c.event("", "project_changed", changed); err != nil {
			return err
		}
		if err := c.loadProjects(); err != nil {
			return err
		}
		outs, err := c.projectOuts()
		for _, po := range outs {
			if po.ID == pr.ID {
				out = po
			}
		}
		return err
	})
	return out, err
}
