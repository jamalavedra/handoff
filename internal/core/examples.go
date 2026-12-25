package core

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// What a new workspace starts with: example tasks, a note about notes, and, once an agent is set up, a
// paused daily briefing. All the copy is here.

const (
	exampleLabel  = "Example"
	examplePrefix = "example-" // external_id of an example, which clear_examples goes by: people may use the label
	exampleAgent  = examplePrefix + "research"
	briefingID    = "daily-briefing"
)

func exampleTasks(today time.Time) []NewTask {
	friday := today.AddDate(0, 0, (int(time.Friday-today.Weekday())+7)%7)
	return []NewTask{
		{ExternalID: examplePrefix + "dinner", Title: "Plan a team dinner for Friday", Body: "A task is a short text and its steps. Tick them off as you go.",
			Due: friday.Format("2006-01-02"), Todos: []string{"Ask who's coming", "Pick a place", "Book a table", "Send everyone the details"}, Labels: []string{exampleLabel}},
		{ExternalID: exampleAgent, Title: "Research three CRM options", Body: "For a team of ten: price, email sync and how easy it is to move to.",
			Unassigned: true, Labels: []string{exampleLabel}},
		{ExternalID: examplePrefix + "mention", Title: "Try @mentioning the agent", Body: "Open this task's chat, type @ and pick an agent, then ask it something. An admin sets the agent up in Settings, under Triage.",
			Labels: []string{exampleLabel}},
	}
}

var exampleNote = CreateNoteIn{Project: DefaultProject, Title: "How notes work", Body: `Notes are what the team knows about a project: background, preferences, decisions.

- The agent reads a project's notes before it works on the project's tasks, so what you write here shapes its work.
- It only writes a note when someone asks it to.

Try it: write down what your team is working on this month.`}

var briefing = NewTask{ExternalID: briefingID, Title: "Daily briefing", Repeat: "daily", RunAt: "08:00", Paused: true, Unassigned: true,
	Body: `Write my morning briefing as your reply. Look these up with search_tasks:
1. Due today and assigned to me.
2. Overdue and assigned to me.
3. Finished by agents since yesterday morning (status done, sort recent).
4. Waiting on me (waiting_on is my name).
Give each its own short list of task titles, leave out the empty ones, and end with the one to start with. If there is nothing at all, say so in one line. Only look: change no tasks and ask nothing.`}

// seedExamples fills a new workspace, as its first admin.
func (s *Service) seedExamples(ctx context.Context, tx pgx.Tx, org *Org, admin *Member) error {
	c := &call{ctx: ctx, tx: tx, p: &Principal{Org: org, Member: admin, Via: "web"}, s: s, mine: true}
	if err := c.load(); err != nil {
		return err
	}
	for _, nt := range exampleTasks(time.Now().UTC()) {
		if _, _, err := c.createOne(nt); err != nil {
			return err
		}
	}
	_, err := c.createNote(exampleNote)
	return err
}

type ClearExamplesOut struct {
	Cleared int `json:"cleared"`
}

// ClearExamples moves the example tasks to the trash.
func (s *Service) ClearExamples(ctx context.Context, p *Principal, _ struct{}) (ClearExamplesOut, error) {
	var out ClearExamplesOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can clear the example tasks")
		}
		rs, err := c.queryTasks("starts_with(t.external_id, $1) AND t.deleted_at IS NULL AND t.project_id = ANY($2::uuid[])", examplePrefix, c.visible)
		if err != nil {
			return err
		}
		for _, r := range rs {
			if err := c.trash(r.ID, "example cleared"); err != nil {
				return err
			}
		}
		out.Cleared = len(rs)
		return nil
	})
	return out, err
}

// welcomeAgent runs when a workspace first gets its agent: it takes the example made for it, and a paused
// daily briefing waits to be turned on. Setting an agent up again adds nothing.
func (c *call) welcomeAgent(agent *Member) error {
	var example string
	err := c.tx.QueryRow(c.ctx, `SELECT id FROM tasks WHERE external_id = $1 AND assignee_id IS NULL AND status = 'open' AND deleted_at IS NULL
		AND project_id = ANY($2::uuid[])`, exampleAgent, c.visible).Scan(&example)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if example != "" {
		if _, err := c.updateTask(UpdateTaskIn{ID: example, Assignee: &agent.ID}); err != nil {
			return err
		}
	}
	var had bool
	if err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM tasks WHERE external_id = $1)`, briefingID).Scan(&had); err != nil || had {
		return err
	}
	nt := briefing
	nt.Due = c.p.Member.now().Format("2006-01-02")
	id, _, err := c.createOne(nt)
	if err != nil {
		return err
	}
	// Set quietly: nobody handed the agent anything yet.
	_, err = c.tx.Exec(c.ctx, `UPDATE tasks SET assignee_id = $2 WHERE id = $1`, id, agent.ID)
	return err
}

type BriefingOut struct {
	ID     string `json:"id"`
	RunAt  string `json:"run_at,omitempty"`
	Paused bool   `json:"paused"`
}

// briefingOut is the daily briefing's current occurrence, if there still is one.
func (c *call) briefingOut() (*BriefingOut, error) {
	var o BriefingOut
	err := c.tx.QueryRow(c.ctx, `SELECT t.id, t.run_at, t.paused FROM tasks t JOIN tasks f ON f.org_id = t.org_id AND f.id = coalesce(t.series_id, t.id)
		WHERE f.external_id = $1 AND t.repeat <> '' AND t.status IN ('open', 'in_progress') AND t.deleted_at IS NULL AND t.project_id = ANY($2::uuid[])
		ORDER BY t.created_at DESC LIMIT 1`, briefingID, c.visible).Scan(&o.ID, &o.RunAt, &o.Paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &o, err
}
