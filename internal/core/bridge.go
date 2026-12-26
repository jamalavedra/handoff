package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/auth"
)

// Bridged agents are a coding tool on their owner's own computer. `handoff bridge` (internal/bridge)
// keeps them on the line there: it waits for runs, starts the tool in the folder chosen on that computer,
// and brings back its steps and its answer.
//
// Only the agent's owner, or someone the owner allowed on the computer, can cause a run, and only by
// asking in person: not a guest, not an agent (the person's own assistant included), not text in a task.
// That is decided here when they ask, again when the run starts, and once more on the computer. While a run goes on
// the agent's key reaches only what everyone who can open the task sees (audience.go), and between runs
// it reaches nothing.

const (
	bridgeOnline = "75 seconds" // the bridge calls at least every 25 seconds
	bridgeLease  = "90 seconds"
	bridgeWait   = 25 * time.Second
)

// liveBridges are the agents whose computer still holds a working key.
const liveBridges = `agent_bridges b JOIN api_keys k ON k.id = b.key_id AND k.revoked_at IS NULL`

// BridgeOut is the computer an agent works on, as the Agents page shows it.
type BridgeOut struct {
	Tool     string `json:"tool" jsonschema:"claude or codex"`
	Computer string `json:"computer"`
	Online   bool   `json:"online"`
	Mode     string `json:"mode" jsonschema:"edit (changes files in its folder and nothing else) or full (runs any command)"`
	// Folder and the rest are for the agent's owner and admins.
	Folder       string   `json:"folder,omitempty"`
	LimitMinutes int      `json:"limit_minutes,omitempty"`
	Allowed      []string `json:"allowed,omitempty" jsonschema:"emails of the people besides the owner who can start it"`
	LastSeenAt   string   `json:"last_seen_at,omitempty"`
}

// RunNowOut is the work waiting or going on for a task on someone's own computer.
type RunNowOut struct {
	ID        string     `json:"id"`
	Agent     *MemberRef `json:"agent"`
	For       *MemberRef `json:"for"`
	State     string     `json:"state" jsonschema:"queued or running"`
	Stopping  bool       `json:"stopping,omitempty"`
	Computer  string     `json:"computer"`
	Online    bool       `json:"online"`
	StartedAt string     `json:"started_at,omitempty"`
}

// bridged returns the active agents on someone's own computer. One Handoff runs itself is run by it alone.
func (c *call) bridged() (map[string]bool, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT b.agent_id::text FROM `+liveBridges+` WHERE b.agent_id NOT IN (SELECT h.agent_id FROM `+hostedAgents+` h)`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, id := range ids {
		if m := c.members[id]; m != nil && m.Status == "active" {
			out[id] = true
		}
	}
	return out, err
}

func (c *call) bridgeOuts() (map[string]*BridgeOut, error) {
	out := map[string]*BridgeOut{}
	if c.p.Member.IsAgent() {
		return out, nil
	}
	rows, err := c.tx.Query(c.ctx, `SELECT b.agent_id::text, b.tool, b.computer, b.folder, b.mode, b.limit_minutes, b.allowed, b.last_seen_at,
		coalesce(b.last_seen_at > now() - interval '`+bridgeOnline+`', false) FROM `+liveBridges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var seen *time.Time
		o := &BridgeOut{}
		if err := rows.Scan(&id, &o.Tool, &o.Computer, &o.Folder, &o.Mode, &o.LimitMinutes, &o.Allowed, &seen, &o.Online); err != nil {
			return nil, err
		}
		o.LastSeenAt = ts(seen)
		if m := c.members[id]; m == nil || (m.OwnerID != c.p.Member.ID && !c.p.IsAdmin()) {
			o.Folder, o.LimitMinutes, o.Allowed = "", 0, nil
		}
		out[id] = o
	}
	return out, rows.Err()
}

// bridgeAsk is someone asking an agent on a computer to work on a task.
type bridgeAsk struct {
	task, kind string // kind: assigned, message or run_now
	comment    *string
	explicit   bool // they asked this agent by name, rather than writing on a task it has
	repeats    bool
}

// mayStart says whether m can cause a run of the agent: its owner, or a person the owner allowed.
func mayStart(m, agent *Member, allowed []string) bool {
	if m == nil || agent == nil || m.IsAgent() || m.Role == roleGuest || m.Status != "active" {
		return false
	}
	return m.ID == agent.OwnerID || (m.Email != "" && slices.Contains(allowed, strings.ToLower(m.Email)))
}

// askBridge queues a run for an agent on someone's computer, or has the agent say in the chat why nothing
// starts. It answers "queued", "refused", or "" for an agent that isn't on one (or is the caller).
func (c *call) askBridge(to *Member, a bridgeAsk) (string, error) {
	if to == nil || !to.IsAgent() || to.ID == c.p.Member.ID {
		return "", nil
	}
	bridged, err := c.bridged()
	if err != nil || !bridged[to.ID] {
		return "", err
	}
	var allowed []string
	if err := c.tx.QueryRow(c.ctx, `SELECT allowed FROM agent_bridges WHERE agent_id = $1`, to.ID).Scan(&allowed); err != nil {
		return "", err
	}
	owner := c.ref(to.OwnerID).Name
	var project string
	if err := c.tx.QueryRow(c.ctx, `SELECT project_id::text FROM tasks WHERE id = $1`, a.task).Scan(&project); err != nil {
		return "", err
	}
	why := ""
	switch {
	case c.p.Member.IsAgent():
		why = "I work on " + owner + "'s own computer, so I only start when a person asks me. " + owner + " can mention me here to start."
	case !mayStart(c.p.Member, to, allowed):
		why = "I work on " + owner + "'s own computer, so only " + owner + " and people they allowed can start me. Nothing was started."
	case !seesProject(c.projects[project], c.members[to.OwnerID], to):
		why = "I can't open this project, so I haven't started. " + owner + " can change what I see on the Agents page."
	case a.repeats && a.kind == "assigned":
		why = "I don't start on a schedule. Press Run now, or mention me here, when you want this done."
	}
	if why == "" {
		_, err := c.tx.Exec(c.ctx, `INSERT INTO bridge_runs (org_id, agent_id, task_id, requester_id, comment_ids, kind) VALUES ($1, $2, $3, $4, array_remove(ARRAY[$5::uuid], NULL), $6)
			ON CONFLICT (org_id, agent_id, task_id) WHERE state = 'queued' DO UPDATE SET requester_id = EXCLUDED.requester_id,
				comment_ids = bridge_runs.comment_ids || EXCLUDED.comment_ids`, c.p.Org.ID, to.ID, a.task, c.p.Member.ID, a.comment, a.kind)
		return "queued", err
	}
	// A person who asks for this agent always gets an answer. Anyone else is told once per task, so two
	// agents never answer each other in circles.
	var told bool
	if err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM bridge_runs WHERE agent_id = $1 AND task_id = $2 AND requester_id = $3 AND state = 'refused')`,
		to.ID, a.task, c.p.Member.ID).Scan(&told); err != nil {
		return "", err
	}
	if told && (!a.explicit || c.p.Member.IsAgent() || c.p.IsGuest()) {
		return "refused", nil
	}
	if _, err := c.tx.Exec(c.ctx, `INSERT INTO bridge_runs (org_id, agent_id, task_id, requester_id, kind, state, ended_at)
		VALUES ($1, $2, $3, $4, $5, 'refused', now())`, c.p.Org.ID, to.ID, a.task, c.p.Member.ID, a.kind); err != nil {
		return "", err
	}
	// Once this is committed, so its answer comes after what it answers.
	s, ctx, org := c.s, context.WithoutCancel(c.ctx), c.p.Org
	c.after = append(c.after, func() {
		agent, err := s.Principal(ctx, org, to.ID, "bridge")
		if err == nil {
			err = s.run(ctx, agent, func(c *call) error { return c.addComment(a.task, why, commentExtra{}) })
		}
		if err != nil {
			slog.Warn("bridge: refusal", "task", a.task, "err", err)
		}
	})
	return "refused", nil
}

// dropRuns drops the work waiting for an agent whose computer has no working key any more. A run going
// on ends by itself when its lease runs out.
func (c *call) dropRuns(agentID string) error {
	_, err := c.tx.Exec(c.ctx, `UPDATE bridge_runs SET state = 'dropped', ended_at = now()
		WHERE agent_id = $1 AND state = 'queued' AND agent_id NOT IN (SELECT b.agent_id FROM `+liveBridges+`)`, agentID)
	return err
}

// activeRun is what a person sees going on for a task on someone's computer, if anything.
func (c *call) activeRun(taskID string) (*RunNowOut, error) {
	if c.p.Member.IsAgent() || c.p.IsGuest() {
		return nil, nil
	}
	var o RunNowOut
	var agent, requester string
	var started *time.Time
	err := c.tx.QueryRow(c.ctx, `SELECT r.id::text, r.agent_id::text, r.requester_id::text, r.state, r.stop_requested, r.started_at, b.computer,
			coalesce(b.last_seen_at > now() - interval '`+bridgeOnline+`', false)
		FROM bridge_runs r JOIN agent_bridges b ON b.org_id = r.org_id AND b.agent_id = r.agent_id
		WHERE r.task_id = $1 AND r.state IN ('queued', 'running') ORDER BY r.state = 'running' DESC, r.created_at LIMIT 1`, taskID).
		Scan(&o.ID, &agent, &requester, &o.State, &o.Stopping, &started, &o.Computer, &o.Online)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	o.Agent, o.For, o.StartedAt = c.ref(agent), c.ref(requester), ts(started)
	return &o, err
}

type StopRunIn struct {
	ID string `json:"id" jsonschema:"task id"`
}

type StopRunOut struct {
	Stopped int `json:"stopped"`
}

// StopRun stops the work waiting or going on for a task on someone's computer. Any person who can see
// the task may: stopping is always safe.
func (s *Service) StopRun(ctx context.Context, p *Principal, in StopRunIn) (StopRunOut, error) {
	var out StopRunOut
	err := s.run(ctx, p, func(c *call) error {
		if p.Member.IsAgent() {
			return errf(ErrForbidden, "only people can stop a run")
		}
		r, err := c.getTask(in.ID, true, false)
		if err != nil {
			return err
		}
		tag, err := c.tx.Exec(c.ctx, `UPDATE bridge_runs SET stop_requested = true, stopped_by = $2,
				state = CASE state WHEN 'queued' THEN 'stopped' ELSE state END, ended_at = CASE state WHEN 'queued' THEN now() END
			WHERE task_id = $1 AND state IN ('queued', 'running') AND NOT stop_requested`, r.ID, p.Member.ID)
		if err != nil {
			return err
		}
		if out.Stopped = int(tag.RowsAffected()); out.Stopped == 0 {
			return errf(ErrConflict, "nothing is running on this task any more")
		}
		return c.event(r.ID, "run_stopped", nil)
	})
	return out, err
}

// ---- pairing ----

// BridgeTools are the tools a computer can be paired for, with their names.
var BridgeTools = map[string]string{"claude": "Claude Code", "codex": "Codex"}

type BridgeChoice struct {
	Tool    string       `json:"tool"`
	Name    string       `json:"name"`
	Agent   string       `json:"agent" jsonschema:"the agent it was before on this computer; empty to make a new one"`
	Options []*MemberRef `json:"options" jsonschema:"agents the person owns that it can be instead"`
}

// ownAgents are the ones a person can put on their computer: their own, not those of others an admin
// manages, and none Handoff runs itself.
func (c *call) ownAgents() (map[string]*Member, error) {
	hosted, err := c.hosted()
	out := map[string]*Member{}
	for id, m := range c.members {
		if m.IsAgent() && m.OwnerID == c.p.Member.ID && m.Status == "active" && !hosted[id] {
			out[id] = m
		}
	}
	return out, err
}

// BridgeChoices is what the person approving a computer picks from, for each tool found on it.
func (s *Service) BridgeChoices(ctx context.Context, p *Principal, computer string, tools []string) ([]BridgeChoice, error) {
	out := []BridgeChoice{}
	err := s.run(ctx, p, func(c *call) error {
		own, err := c.ownAgents()
		if err != nil {
			return err
		}
		opts := []*MemberRef{}
		for id := range own {
			opts = append(opts, c.ref(id))
		}
		slices.SortFunc(opts, func(a, b *MemberRef) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
		for _, t := range tools {
			o := BridgeChoice{Tool: t, Name: BridgeTools[t], Options: opts}
			var before string
			err := c.tx.QueryRow(c.ctx, `SELECT agent_id::text FROM agent_bridges WHERE tool = $1 AND computer = $2 AND agent_id::text = ANY($3)
				ORDER BY paired_at DESC LIMIT 1`, t, computer, ids(opts)).Scan(&before)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			o.Agent = before
			out = append(out, o)
		}
		return nil
	})
	return out, err
}

func ids(ms []*MemberRef) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

// BridgeAgents settles which agent each tool on the computer becomes: the one the person picked, or a new one.
func (s *Service) BridgeAgents(ctx context.Context, p *Principal, computer string, tools []string, picks map[string]string) (map[string]string, error) {
	out := map[string]string{}
	err := s.run(ctx, p, func(c *call) error {
		own, err := c.ownAgents()
		if err != nil {
			return err
		}
		for _, t := range tools {
			id := picks[t]
			if id == "" {
				name := BridgeTools[t] + " (" + p.Member.Name + ")"
				for _, m := range c.members {
					if m.Status != "revoked" && strings.EqualFold(m.Name, name) {
						name = BridgeTools[t] + " (" + p.Member.Name + ", " + computer + ")" // told apart when mentioned
						break
					}
				}
				m, err := c.createAgent(clip(name, 70), nil, "")
				if err != nil {
					return err
				}
				id = m.ID
			} else if own[id] == nil {
				return errf(ErrForbidden, "pick an agent you own")
			}
			for _, other := range out {
				if other == id {
					return errf(ErrInvalid, "pick a different agent for each tool")
				}
			}
			out[t] = id
			if err := c.event("", "bridge_paired", map[string]any{"agent_id": id, "name": c.members[id].Name, "computer": computer}); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// ---- what the computer calls ----

// ErrNoRun is what a computer's key gets between runs.
var ErrNoRun = errf(ErrForbidden, "this key works only while its computer is doing a task")

// KeyPrincipal narrows an agent on a paired computer to the run it's on: what everyone who can open that
// task sees, or that task alone while guests read its chat. That goes for every key and sign-in the agent
// has, since the tool may find another one on the computer. Between runs the computer's own key is refused
// and the others, which its owner uses elsewhere, work as usual.
func (s *Service) KeyPrincipal(ctx context.Context, p *Principal, key string) (*Principal, error) {
	if p.IsGuest() {
		return nil, ErrGuest
	}
	var project, task *string
	var guests, computer bool
	err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT t.id, t.project_id::text, EXISTS (SELECT 1 FROM task_shares s WHERE s.task_id = t.id AND s.revoked_at IS NULL), k.token_hash = $2
			FROM `+liveBridges+` LEFT JOIN bridge_runs r ON r.org_id = b.org_id AND r.agent_id = b.agent_id AND r.state = 'running'
			LEFT JOIN tasks t ON t.org_id = r.org_id AND t.id = r.task_id AND t.deleted_at IS NULL
			WHERE b.agent_id = $1`, p.Member.ID, auth.Hash(key)).Scan(&task, &project, &guests, &computer)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if task == nil {
		if computer {
			return nil, ErrNoRun
		}
		return p, nil
	}
	n := *p
	if guests {
		n.only = *task
	}
	n.within, err = s.readersSee(ctx, p, *project)
	return &n, err
}

// MayCall says whether the principal can use a tool: on a task guests read, only those that work on it.
func (p *Principal) MayCall(tool string) bool {
	return p.only == "" || slices.Contains(guestChatTools, tool)
}

// IsBridgeKey reports whether the key is the one a paired computer holds.
func (s *Service) IsBridgeKey(ctx context.Context, p *Principal, key string) (ok bool, err error) {
	if p.IsGuest() {
		return false, ErrGuest
	}
	err = s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+liveBridges+` WHERE k.token_hash = $1)`, auth.Hash(key)).Scan(&ok)
	})
	return ok, err
}

type BridgePollIn struct {
	Computer     string   `json:"computer"`
	Folder       string   `json:"folder"`
	Mode         string   `json:"mode"`
	LimitMinutes int      `json:"limit_minutes"`
	Allowed      []string `json:"allowed"`
	Run          string   `json:"run"`   // the run it has in hand, if any
	Fresh        bool     `json:"fresh"` // the bridge just started: whatever it ran before is over
	Leave        bool     `json:"leave"` // it's stopping: show it as offline right away
}

type BridgePollOut struct {
	Run  string `json:"run,omitempty"`  // a run to start
	Stop bool   `json:"stop,omitempty"` // the run in hand is to stop, or isn't its own any more
}

// BridgePoll keeps an agent online and waits for its next run, or for a reason to stop the one in hand.
func (s *Service) BridgePoll(ctx context.Context, p *Principal, in BridgePollIn) (BridgePollOut, error) {
	var out BridgePollOut
	if p.IsGuest() {
		return out, ErrGuest
	}
	if in.Mode != "edit" && in.Mode != "full" {
		return out, errf(ErrInvalid, "mode must be edit or full")
	}
	if len(in.Allowed) > 50 || len(in.Folder) > 1000 {
		return out, errf(ErrInvalid, "too long")
	}
	allowed := []string{}
	for _, e := range in.Allowed {
		allowed = append(allowed, clip(strings.ToLower(e), 254))
	}
	var lost []string
	err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agent_bridges SET computer = $2, folder = $3, mode = $4, limit_minutes = $5, allowed = $6,
			last_seen_at = CASE WHEN $7 THEN NULL ELSE now() END WHERE agent_id = $1`,
			p.Member.ID, clip(in.Computer, 80), in.Folder, in.Mode, in.LimitMinutes, allowed, in.Leave); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE bridge_runs SET lease_until = now() + interval '`+bridgeLease+`'
			WHERE agent_id = $1 AND id::text = $2 AND state = 'running' AND lease_until > now()`, p.Member.ID, in.Run); err != nil {
			return err
		}
		if !in.Fresh {
			// A run it doesn't name isn't lost: a call given up as one run ended can arrive after the next began.
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM bridge_runs WHERE agent_id = $1 AND state = 'running'`, p.Member.ID)
		if err != nil {
			return err
		}
		lost, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return out, err
	}
	for _, id := range lost {
		if err := s.BridgeFinish(ctx, p, id, BridgeResult{Outcome: "cut_off"}); err != nil && !IsCode(err, ErrConflict) {
			return out, err
		}
	}
	if in.Leave {
		return out, nil
	}
	err = s.waitFor(ctx, p.Member.ID, bridgeWait, func() (bool, error) {
		err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
			if in.Run != "" {
				return tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM bridge_runs WHERE agent_id = $1 AND id::text = $2
					AND state IN ('queued', 'running') AND NOT stop_requested)`, p.Member.ID, in.Run).Scan(&out.Stop)
			}
			err := tx.QueryRow(ctx, `SELECT r.id::text FROM bridge_runs r JOIN `+liveBridges+` ON b.org_id = r.org_id AND b.agent_id = r.agent_id
				WHERE r.agent_id = $1 AND r.state = 'queued' ORDER BY r.created_at LIMIT 1`, p.Member.ID).Scan(&out.Run)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
		return out.Stop || out.Run != "", err
	})
	return out, err
}

// BridgeWork is a run as its computer gets it: who asked for what, and the task to work on.
type BridgeWork struct {
	Skip     bool         `json:"skip,omitempty"` // nothing to do after all
	Kind     string       `json:"kind"`
	From     *MemberRef   `json:"from"`
	Email    string       `json:"email"` // the person's, for the computer to check against its own list
	Message  string       `json:"message,omitempty"`
	Task     TaskOut      `json:"task"`
	Comments []CommentOut `json:"comments"`
	Notes    string       `json:"notes,omitempty"`
	Guests   bool         `json:"guests,omitempty"`
}

// BridgeStart hands a queued run to its computer, if it still stands: who asked may still ask, and there
// is still something to do.
func (s *Service) BridgeStart(ctx context.Context, p *Principal, id string) (BridgeWork, error) {
	var out BridgeWork
	var limit int
	err := s.run(ctx, p, func(c *call) error {
		var task, requester, state string
		var comments []string
		err := c.tx.QueryRow(c.ctx, `SELECT task_id, requester_id::text, comment_ids::text[], kind, state FROM bridge_runs
			WHERE id::text = $1 AND agent_id = $2 FOR UPDATE`, id, p.Member.ID).Scan(&task, &requester, &comments, &out.Kind, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(ErrNotFound, "no run %q", id)
		}
		if err != nil {
			return err
		}
		if state != "queued" {
			out.Skip = true
			return nil
		}
		var allowed []string
		if err := c.tx.QueryRow(c.ctx, `SELECT allowed, limit_minutes FROM agent_bridges WHERE agent_id = $1`, p.Member.ID).Scan(&allowed, &limit); err != nil {
			return err
		}
		from := c.members[requester]
		stands := mayStart(from, p.Member, allowed)
		r, err := c.getTask(task, false, false)
		if err != nil && !IsCode(err, ErrNotFound) {
			return err
		}
		if r == nil || (out.Kind != "message" && (r.AssigneeID != p.Member.ID || r.Status == "done" || r.Status == "cancelled")) {
			stands = false
		}
		// Every message that asked, if it's still there and its author may still ask.
		rows, err := c.tx.Query(c.ctx, `SELECT author_id::text, body FROM comments WHERE id::text = ANY($1) AND deleted_at IS NULL ORDER BY created_at`, comments)
		if err != nil {
			return err
		}
		var author, body string
		var said []string
		if _, err := pgx.ForEachRow(rows, []any{&author, &body}, func() error {
			if m := c.members[author]; mayStart(m, p.Member, allowed) {
				if author != requester {
					body = m.Name + ": " + body
				}
				said = append(said, body)
			}
			return nil
		}); err != nil {
			return err
		}
		if out.Kind == "message" && len(said) == 0 {
			stands = false
		}
		out.Message = strings.Join(said, "\n\n")
		if !stands {
			out.Skip = true
			_, err := c.tx.Exec(c.ctx, `UPDATE bridge_runs SET state = 'dropped', ended_at = now() WHERE id::text = $1`, id)
			return err
		}
		out.From, out.Email, out.Task.ID = c.ref(requester), from.Email, task
		_, err = c.tx.Exec(c.ctx, `UPDATE bridge_runs SET state = 'running', started_at = now(), lease_until = now() + interval '`+bridgeLease+`' WHERE id::text = $1`, id)
		return err
	})
	if err != nil || out.Skip {
		return out, err
	}
	// From here on it reads the task the way the tool will.
	reader := *p
	var project string
	if err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT project_id::text, EXISTS (SELECT 1 FROM task_shares WHERE task_id = $1 AND revoked_at IS NULL) FROM tasks WHERE id = $1`, out.Task.ID).
			Scan(&project, &out.Guests)
	}); err != nil {
		return out, err
	}
	if out.Guests {
		reader.only = out.Task.ID
	}
	if reader.within, err = s.readersSee(ctx, p, project); err != nil {
		return out, err
	}
	if out.Kind != "message" {
		// Claimed, so nobody else starts on it, and every list shows it's being worked on.
		if _, err := s.ClaimTask(ctx, &reader, ClaimTaskIn{ID: out.Task.ID, LeaseMinutes: limit + 5}); err != nil {
			var ce *Error
			if !errors.As(err, &ce) {
				return out, err
			}
			out.Skip = true
			return out, s.BridgeFinish(ctx, p, id, BridgeResult{Outcome: "failed", Body: "I can't start on this yet: " + clip(err.Error(), 200) + ". Mention me here when it's free."})
		}
	}
	d, err := s.GetTask(ctx, &reader, TaskIDIn{ID: out.Task.ID})
	if err != nil {
		return out, err
	}
	out.Task, out.Comments = d.Task, d.Comments[max(0, len(d.Comments)-30):]
	out.Notes, err = s.projectNotes(ctx, &reader, project, d.Task.Project)
	return out, err
}

// BridgeStep shows one step of a run to everyone looking at its task.
func (s *Service) BridgeStep(ctx context.Context, p *Principal, id string, st ActivityStep) error {
	if p.IsGuest() {
		return ErrGuest
	}
	pr := &progress{org: p.Org.ID, turn: "bridge-" + id, agent: p.Member.ref()}
	err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT t.id, t.project_id::text FROM bridge_runs r JOIN tasks t ON t.org_id = r.org_id AND t.id = r.task_id
			WHERE r.id::text = $1 AND r.agent_id = $2 AND r.state = 'running'`, id, p.Member.ID).Scan(&pr.task, &pr.project)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errf(ErrConflict, "this run is over")
	}
	if err == nil {
		s.progressStep(ctx, pr, bridgeStep(st))
	}
	return err
}

// bridgeStep keeps only what a trail shows of a step the computer reports.
func bridgeStep(st ActivityStep) ActivityStep {
	if st.Type != "thought" && st.Type != "write" {
		st.Type = "tool"
	}
	return ActivityStep{Type: st.Type, Text: st.Text, Tool: clip(st.Tool, 80), Error: st.Error}.clipped()
}

// BridgeResult is how a run ended: done, failed, limit, stopped or cut_off, with the tool's last words.
type BridgeResult struct {
	Outcome string         `json:"outcome"`
	Body    string         `json:"body"`
	Steps   []ActivityStep `json:"steps"`

	expired bool // the server's own: only if the computer stopped renewing it
}

const cutOffNote = "I was cut off before I finished: the computer went to sleep, lost its connection, or the bridge on it stopped. What I'd done so far is kept, and I won't start over by myself. Mention me here to go on from there."

// BridgeFinish ends a run once, posting its answer in the same change, so a retried call never posts twice.
// An answer that arrives after the run was given up as cut off is still posted.
func (s *Service) BridgeFinish(ctx context.Context, p *Principal, id string, in BridgeResult) error {
	ctx = context.WithoutCancel(ctx)
	var task, project string
	err := s.run(ctx, p, func(c *call) error {
		var requester, state, stopper string
		var expired bool
		var limit int
		err := c.tx.QueryRow(c.ctx, `SELECT r.task_id, r.requester_id::text, r.state, coalesce(r.stopped_by::text, ''), r.lease_until < now(), b.limit_minutes
			FROM bridge_runs r JOIN agent_bridges b ON b.org_id = r.org_id AND b.agent_id = r.agent_id
			WHERE r.id::text = $1 AND r.agent_id = $2 FOR UPDATE OF r`, id, p.Member.ID).Scan(&task, &requester, &state, &stopper, &expired, &limit)
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(ErrNotFound, "no run %q", id)
		}
		if err != nil {
			return err
		}
		if !(state == "running" || state == "cut_off" && in.Outcome == "done") || (in.expired && !expired) {
			return errf(ErrConflict, "this run is over")
		}
		body := strings.TrimSpace(clipBytes(in.Body, 19000))
		note := ""
		x := commentExtra{}
		switch in.Outcome {
		case "done":
			if body == "" {
				body = "Done."
			}
		case "failed":
			if body == "" {
				body = "I couldn't finish that."
			}
		case "limit":
			note = fmt.Sprintf("I stopped at my time limit of %d minutes. What I'd done so far is kept. Mention me here to go on from there.", limit)
		case "stopped":
			note = "Stopped. What I'd done so far is kept."
			if m := c.members[stopper]; m != nil {
				note = "Stopped by " + m.Name + ". What I'd done so far is kept."
			}
		case "cut_off":
			note = cutOffNote
		default:
			return errf(ErrInvalid, "unknown outcome %q", in.Outcome)
		}
		if note != "" {
			body = strings.TrimSpace(note + "\n\n" + body)
		}
		for _, st := range in.Steps[max(0, len(in.Steps)-progressMaxSteps):] {
			x.activity = append(x.activity, bridgeStep(st))
		}
		end := in.Outcome
		var assignee string
		var back *Member // who it asked something, on a task that was its own
		if err := c.tx.QueryRow(c.ctx, `SELECT project_id::text, coalesce(assignee_id::text, '') FROM tasks WHERE id = $1`, task).Scan(&project, &assignee); err != nil {
			return err
		}
		if end == "done" {
			if asksPerson(body) {
				end = "asked"
				if assignee == p.Member.ID && p.Can(ActUpdate) {
					back = c.members[requester]
				}
			} else {
				x.done = c.members[requester]
			}
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE bridge_runs SET state = $2, ended_at = now() WHERE id::text = $1`, id, end); err != nil {
			return err
		}
		tag, err := c.tx.Exec(c.ctx, `UPDATE tasks SET claimed_by = NULL, claim_expires_at = NULL,
			status = CASE WHEN status = 'in_progress' THEN 'open' ELSE status END, updated_at = now() WHERE id = $1 AND claimed_by = $2`, task, p.Member.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := c.event(task, "released", nil); err != nil {
				return err
			}
		}
		if err := c.addComment(task, body, x); err != nil || back == nil {
			return err
		}
		return c.handBack(task, back)
	})
	if err != nil {
		return err
	}
	s.progressDone(ctx, &progress{org: p.Org.ID, task: task, project: project, turn: "bridge-" + id})
	return nil
}

// RunBridges ends the runs whose computer went quiet, until ctx does.
func (s *Service) RunBridges(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		s.EndLostRuns(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// EndLostRuns says so on each task whose run was cut off by a computer that sleeps, crashed or went away.
func (s *Service) EndLostRuns(ctx context.Context) {
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+orgCols+` FROM orgs`)
	if err != nil {
		slog.Error("bridge sweep", "err", err)
		return
	}
	orgs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Org, error) { return scanOrg(r) })
	if err != nil {
		slog.Error("bridge sweep", "err", err)
		return
	}
	for _, org := range orgs {
		type lost struct{ id, agent string }
		var runs []lost
		err := s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT id::text, agent_id::text FROM bridge_runs WHERE state = 'running' AND lease_until < now()`)
			if err != nil {
				return err
			}
			runs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (l lost, err error) { return l, r.Scan(&l.id, &l.agent) })
			return err
		})
		for _, r := range runs {
			p, perr := s.Principal(ctx, org, r.agent, "bridge")
			if perr == nil {
				err = errors.Join(err, s.BridgeFinish(ctx, p, r.id, BridgeResult{Outcome: "cut_off", expired: true}))
				continue
			}
			if !IsCode(perr, ErrForbidden) {
				err = errors.Join(err, perr)
				continue
			}
			// The agent or its owner is gone: nobody is left to say it.
			err = errors.Join(err, s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE bridge_runs SET state = 'cut_off', ended_at = now() WHERE id::text = $1 AND state = 'running'`, r.id)
				return err
			}))
		}
		if err != nil && !IsCode(err, ErrConflict) {
			slog.Error("bridge sweep", "org", org.Slug, "err", err)
		}
	}
}
