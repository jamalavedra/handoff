package core

import "github.com/jackc/pgx/v5"

// TaskRef names another task.
type TaskRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// related is the tasks linked with this one as related, whichever side it was linked from, that the
// caller can see.
func (c *call) related(id string) ([]TaskRef, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT t.id, t.title, t.status FROM related_tasks r
		JOIN tasks t ON t.org_id = r.org_id AND t.id = CASE WHEN r.a_id = $1 THEN r.b_id ELSE r.a_id END
		WHERE (r.a_id = $1 OR r.b_id = $1) AND t.deleted_at IS NULL AND t.project_id = ANY($2::uuid[]) ORDER BY r.created_at, t.id`, id, c.visible)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TaskRef])
}

// relate links two tasks as related, or unlinks them. Doing either again changes nothing.
func (c *call) relate(in LinkIn) (LinkOut, error) {
	var out LinkOut
	a, err := c.getTask(in.Blocker, false, false)
	if err != nil {
		return out, err
	}
	b, err := c.getTask(in.Blocked, false, false)
	if err != nil {
		return out, err
	}
	if a.ID == b.ID {
		return out, errf(ErrInvalid, "a task can't be related to itself")
	}
	kind, q, args := "related", `INSERT INTO related_tasks (org_id, a_id, b_id, created_by) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		[]any{c.p.Org.ID, min(a.ID, b.ID), max(a.ID, b.ID), c.p.Member.ID}
	if in.Remove {
		kind, q, args = "unrelated", `DELETE FROM related_tasks WHERE org_id = $1 AND a_id = $2 AND b_id = $3`, args[:3]
	}
	tag, err := c.tx.Exec(c.ctx, q, args...)
	if err != nil {
		return out, err
	}
	if tag.RowsAffected() > 0 {
		// Both histories say so, and both open pages refresh.
		if err := c.event(a.ID, kind, map[string]any{"task": b.ID}); err != nil {
			return out, err
		}
		if err := c.event(b.ID, kind, map[string]any{"task": a.ID}); err != nil {
			return out, err
		}
	}
	out.Blocker, out.Blocked = c.out(a, false), c.out(b, false)
	return out, nil
}
