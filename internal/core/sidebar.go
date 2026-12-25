package core

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
)

// projectsSection is the built-in section: it can be moved and folded, not renamed or deleted, and
// holds every project that isn't in another section.
const projectsSection = "projects"

const maxSidebarSections = 50

type SidebarItem struct {
	Kind string `json:"kind" jsonschema:"project"`
	ID   string `json:"id"`
}

type SidebarSection struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Collapsed bool          `json:"collapsed"`
	Items     []SidebarItem `json:"items"`
}

// Sidebar is one member's arrangement. A pinned item keeps its place in its section, to go back to.
type Sidebar struct {
	Pins     []SidebarItem    `json:"pins"`
	Sections []SidebarSection `json:"sections" jsonschema:"in order; the one with id projects is built in"`
}

func (s *Service) GetSidebar(ctx context.Context, p *Principal, _ struct{}) (Sidebar, error) {
	var out Sidebar
	err := s.run(ctx, p, func(c *call) error {
		var err error
		out, err = c.sidebar()
		return err
	})
	return out, err
}

// SetSidebar replaces the caller's arrangement. Items they can't see are dropped, not refused: another
// device may send a layout from before a project went away.
func (s *Service) SetSidebar(ctx context.Context, p *Principal, in Sidebar) (Sidebar, error) {
	var out Sidebar
	err := s.run(ctx, p, func(c *call) error {
		if len(in.Sections) > maxSidebarSections {
			return errf(ErrInvalid, "a sidebar can have at most %d sections", maxSidebarSections)
		}
		// Two devices saving at once take turns; the last one stands, whole.
		if _, err := c.tx.Exec(c.ctx, `SELECT 1 FROM members WHERE id = $1 FOR UPDATE`, p.Member.ID); err != nil {
			return err
		}
		for _, t := range []string{"sidebar_items", "sidebar_sections"} {
			if _, err := c.tx.Exec(c.ctx, `DELETE FROM `+t+` WHERE member_id = $1`, p.Member.ID); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for i, sec := range in.Sections {
			name := oneLine(sec.Name)
			if sec.ID == projectsSection {
				name = "Projects"
			}
			if name == "" || len(name) > 80 {
				return errf(ErrInvalid, "section name must be 1-80 characters")
			}
			if sec.ID == "" || len(sec.ID) > 64 || seen[sec.ID] {
				return errf(ErrInvalid, "each section needs its own id, up to 64 characters")
			}
			seen[sec.ID] = true
			if _, err := c.tx.Exec(c.ctx, `INSERT INTO sidebar_sections (org_id, member_id, id, name, position, collapsed) VALUES ($1, $2, $3, $4, $5, $6)`,
				p.Org.ID, p.Member.ID, sec.ID, name, i, sec.Collapsed); err != nil {
				return err
			}
			for n, it := range sec.Items {
				if err := c.placeItem(it, `section_id, position) VALUES ($1, $2, $3, $4, $5, $6)
					ON CONFLICT (org_id, member_id, kind, ref_id) DO NOTHING`, sec.ID, n); err != nil {
					return err
				}
			}
		}
		for n, it := range in.Pins {
			if err := c.placeItem(it, `pin_position) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (org_id, member_id, kind, ref_id) DO UPDATE SET pin_position = EXCLUDED.pin_position`, n); err != nil {
				return err
			}
		}
		// Only the member's own screens hear it. It isn't history, so there's no event.
		b, _ := json.Marshal(map[string]string{"org": p.Org.ID, "kind": "sidebar", "member": p.Member.ID})
		if _, err := c.tx.Exec(c.ctx, `SELECT pg_notify('handoff_live', $1)`, string(b)); err != nil {
			return err
		}
		var err error
		out, err = c.sidebar()
		return err
	})
	return out, err
}

// placeItem stores an item the caller can see; rest completes the insert.
func (c *call) placeItem(it SidebarItem, rest string, args ...any) error {
	if it.Kind != "project" {
		return errf(ErrInvalid, "unknown sidebar item kind %q", it.Kind)
	}
	if !c.canSeeProject(it.ID) {
		return nil
	}
	_, err := c.tx.Exec(c.ctx, `INSERT INTO sidebar_items (org_id, member_id, kind, ref_id, `+rest,
		append([]any{c.p.Org.ID, c.p.Member.ID, it.Kind, it.ID}, args...)...)
	return err
}

// sidebar is the caller's arrangement of what they can see now, complete: the projects section is
// always there, with every project not placed elsewhere.
func (c *call) sidebar() (Sidebar, error) {
	out := Sidebar{Pins: []SidebarItem{}, Sections: []SidebarSection{}}
	rows, err := c.tx.Query(c.ctx, `SELECT id, name, collapsed FROM sidebar_sections WHERE member_id = $1 ORDER BY position`, c.p.Member.ID)
	if err != nil {
		return out, err
	}
	var sec SidebarSection
	if _, err := pgx.ForEachRow(rows, []any{&sec.ID, &sec.Name, &sec.Collapsed}, func() error {
		sec.Items = []SidebarItem{}
		out.Sections = append(out.Sections, sec)
		return nil
	}); err != nil {
		return out, err
	}
	at := map[string]int{}
	for i, s := range out.Sections {
		at[s.ID] = i
	}
	if _, ok := at[projectsSection]; !ok {
		at[projectsSection] = len(out.Sections)
		out.Sections = append(out.Sections, SidebarSection{ID: projectsSection, Name: "Projects", Items: []SidebarItem{}})
	}
	place := func(where string, fn func(it SidebarItem, section string)) error {
		rows, err := c.tx.Query(c.ctx, `SELECT kind, ref_id, coalesce(section_id, '') FROM sidebar_items WHERE member_id = $1 AND `+where, c.p.Member.ID)
		if err != nil {
			return err
		}
		var it SidebarItem
		var section string
		_, err = pgx.ForEachRow(rows, []any{&it.Kind, &it.ID, &section}, func() error {
			if c.canSeeProject(it.ID) {
				fn(it, section)
			}
			return nil
		})
		return err
	}
	if err := place(`pin_position IS NOT NULL ORDER BY pin_position`, func(it SidebarItem, _ string) {
		out.Pins = append(out.Pins, it)
	}); err != nil {
		return out, err
	}
	placed := map[string]bool{}
	if err := place(`section_id IS NOT NULL ORDER BY position`, func(it SidebarItem, section string) {
		sec := &out.Sections[at[section]]
		sec.Items = append(sec.Items, it)
		placed[it.ID] = true
	}); err != nil {
		return out, err
	}
	rest := &out.Sections[at[projectsSection]]
	for _, id := range c.visible {
		if !placed[id] {
			rest.Items = append(rest.Items, SidebarItem{Kind: "project", ID: id})
		}
	}
	return out, nil
}

// sidebarOrder is the visible projects as the caller's sidebar lists them: pins, then each section.
func (c *call) sidebarOrder() ([]string, error) {
	sb, err := c.sidebar()
	if err != nil {
		return nil, err
	}
	items := sb.Pins
	for _, sec := range sb.Sections {
		items = append(items, sec.Items...)
	}
	var ids []string
	for _, it := range items {
		if !slices.Contains(ids, it.ID) {
			ids = append(ids, it.ID)
		}
	}
	return ids, nil
}
