package core

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Following a task or project tells a person about every change to it, in their inbox. Muting one keeps
// only what is meant for them: it takes back following the project around a task, and the "changed"
// marker in lists. A task's own setting wins over its project's.

type FollowIn struct {
	Task    string `json:"task,omitempty" jsonschema:"task id; or pass project"`
	Project string `json:"project,omitempty" jsonschema:"project id or name"`
	Mode    string `json:"mode" jsonschema:"follow, mute, or empty for neither"`
}

type FollowOut struct {
	Kind string `json:"kind" jsonschema:"task or project"`
	ID   string `json:"id"`
	Mode string `json:"mode" jsonschema:"follow or mute"`
}

type FollowsOut struct {
	Follows []FollowOut `json:"follows"`
}

// Follow sets how much the caller hears about one task or project.
func (s *Service) Follow(ctx context.Context, p *Principal, in FollowIn) (FollowsOut, error) {
	var out FollowsOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people follow tasks and projects")
		}
		if (in.Task == "") == (in.Project == "") {
			return errf(ErrInvalid, "pass a task or a project")
		}
		if in.Mode != "" && in.Mode != "follow" && in.Mode != "mute" {
			return errf(ErrInvalid, "mode must be follow, mute or empty")
		}
		kind, id := "task", ""
		if in.Task != "" {
			t, err := c.getTask(in.Task, true, false)
			if err != nil {
				return err
			}
			id = t.ID
		} else {
			pr, err := c.resolveProject(in.Project)
			if err != nil {
				return err
			}
			kind, id = "project", pr.ID
		}
		q, args := `DELETE FROM follows WHERE member_id = $1 AND kind = $2 AND ref_id = $3`, []any{p.Member.ID, kind, id}
		if in.Mode != "" {
			q = `INSERT INTO follows (member_id, kind, ref_id, org_id, mode) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (org_id, member_id, kind, ref_id) DO UPDATE SET mode = EXCLUDED.mode`
			args = append(args, p.Org.ID, in.Mode)
		}
		if _, err := c.tx.Exec(c.ctx, q, args...); err != nil {
			return err
		}
		var err error
		out, err = c.follows()
		return err
	})
	return out, err
}

func (s *Service) ListFollows(ctx context.Context, p *Principal, _ struct{}) (FollowsOut, error) {
	var out FollowsOut
	err := s.run(ctx, p, func(c *call) (err error) {
		out, err = c.follows()
		return err
	})
	return out, err
}

func (c *call) follows() (FollowsOut, error) {
	out := FollowsOut{Follows: []FollowOut{}}
	rows, err := c.tx.Query(c.ctx, `SELECT kind, ref_id, mode FROM follows WHERE member_id = $1 ORDER BY kind, ref_id`, c.p.Member.ID)
	if err != nil {
		return out, err
	}
	out.Follows, err = pgx.CollectRows(rows, pgx.RowToStructByPos[FollowOut])
	return out, err
}

// muted: the caller muted task t, or its project without a setting of its own on the task.
const muted = `coalesce((SELECT f.mode = 'mute' FROM follows f WHERE f.org_id = t.org_id AND f.member_id::text = current_setting('app.member_id', true)
	AND ((f.kind = 'task' AND f.ref_id = t.id) OR (f.kind = 'project' AND f.ref_id = t.project_id::text)) ORDER BY f.kind DESC LIMIT 1), false)`

// tellFollowers puts a change in the inbox of the people who follow what it's about: a task, or the
// project a task or note is in. Someone this change already told in another way (a mention) isn't told
// twice, and a reaction isn't a change.
func (c *call) tellFollowers(taskID, kind string, data map[string]any) error {
	note, _ := data["note_id"].(string)
	if taskID == "" && note == "" || kind == "reacted" {
		return nil
	}
	project, _ := data["project_id"].(string)
	if taskID != "" {
		note = ""
	}
	rows, err := c.tx.Query(c.ctx, `WITH about AS (SELECT CASE WHEN $1 = '' THEN $2 ELSE (SELECT project_id::text FROM tasks WHERE id = $1) END AS project)
		SELECT f.member_id::text, a.project FROM about a JOIN follows f ON f.mode = 'follow' AND
			((f.kind = 'task' AND f.ref_id = $1) OR (f.kind = 'project' AND f.ref_id = a.project
				AND NOT EXISTS (SELECT 1 FROM follows o WHERE o.member_id = f.member_id AND o.kind = 'task' AND o.ref_id = $1)))
		WHERE f.member_id <> $3 AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.member_id = f.member_id AND n.kind <> 'followed'
			AND n.created_at = now() AND coalesce(n.task_id, n.note_id) = coalesce(nullif($1, ''), $4))`, taskID, project, c.p.Member.ID, note)
	if err != nil {
		return err
	}
	var id string
	var ids []string
	if _, err := pgx.ForEachRow(rows, []any{&id, &project}, func() error {
		ids = append(ids, id)
		return nil
	}); err != nil || len(ids) == 0 {
		return err
	}
	pr := c.projects[project]
	if c.p.IsGuest() { // whose own call knows no projects
		all, err := listProjects(c.ctx, c.tx)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(all, func(p *Project) bool { return p.ID == project }); i >= 0 {
			pr = all[i]
		}
	}
	ids = slices.DeleteFunc(ids, func(id string) bool {
		m := c.members[id]
		return m == nil || m.Status != "active" || m.Role == roleGuest || !seesProject(pr, m, m)
	})
	// A message's notification follows its edits, and goes when it's deleted, like a mention's.
	_, err = c.tx.Exec(c.ctx, `INSERT INTO notifications (org_id, member_id, kind, task_id, note_id, actor_id, excerpt, comment_id)
		SELECT $1, m, 'followed', nullif($3, ''), nullif($4, ''), $5, $6, (SELECT id FROM comments
			WHERE $7 = 'commented' AND task_id = $3 AND author_id = $5 AND created_at = now() LIMIT 1) FROM unnest($2::uuid[]) m`,
		c.p.Org.ID, ids, taskID, note, c.p.Member.ID, excerpt(changeText(kind, data)), kind)
	return err
}

// changeText says what changed in a few words, for the inbox and the daily email.
func changeText(kind string, data map[string]any) string {
	str := func(k string) string { s, _ := data[k].(string); return s }
	with := func(what, detail string) string {
		if detail == "" {
			return what
		}
		return what + ": " + detail
	}
	switch kind {
	case "commented":
		return str("excerpt")
	case "created", "note_created":
		return "Added it"
	case "updated", "note_updated":
		var fields []string
		for k, name := range changeNames {
			if _, ok := data[k]; ok && (kind == "updated" || k != "title" || data["from_title"] != nil) {
				fields = append(fields, name)
			}
		}
		slices.Sort(fields)
		return with("Changed it", strings.Join(slices.Compact(fields), ", "))
	case "closed":
		if str("status") == "cancelled" {
			return with("Archived it", str("reason"))
		}
		return with("Marked it done", str("reason"))
	case "note_commented":
		return "Commented on it"
	case "claimed":
		return "Started working on it"
	case "released":
		return "Stopped working on it"
	case "trashed", "note_trashed":
		return "Moved it to the trash"
	case "restored", "note_restored":
		return "Brought it back from the trash"
	case "todos_added":
		todos, _ := data["todos"].([]string)
		return with("Added todos", strings.Join(todos, " · "))
	case "todo_updated":
		if done, ok := data["done"].(bool); ok && done {
			return with("Ticked a todo", str("text"))
		}
		return with("Changed a todo", str("text"))
	case "todo_removed":
		return with("Removed a todo", str("text"))
	case "file_added":
		return with("Attached a file", str("file"))
	case "file_removed":
		return with("Deleted a file", str("file"))
	}
	return firstUpper(strings.ReplaceAll(strings.TrimPrefix(kind, "note_"), "_", " "))
}

func firstUpper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var changeNames = map[string]string{"title": "title", "body": "text", "status": "status", "priority": "priority", "assignee": "assignee",
	"due": "due date", "labels": "labels", "project": "project", "repeat": "repeat", "run_at": "time", "paused": "paused", "props": "properties"}
