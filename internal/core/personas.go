package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Personas: agents with their own instructions that Handoff runs itself, like the workspace's agent. They
// answer when @mentioned in a task's chat and take on tasks handed to them, with that agent's endpoint and
// key, the same tools, notes and memory, and their instructions on top.

const maxInstructions = 8000

type PersonaOut struct {
	Agent        *MemberRef `json:"agent"`
	Instructions string     `json:"instructions" jsonschema:"markdown"`
	Model        string     `json:"model,omitempty" jsonschema:"empty uses the workspace agent's model"`
	UpdatedAt    string     `json:"updated_at"`
}

type PersonasOut struct {
	Personas []PersonaOut `json:"personas"`
}

type SetPersonaIn struct {
	Agent        string  `json:"agent" jsonschema:"agent id or name"`
	Instructions string  `json:"instructions" jsonschema:"markdown: who it is and how it works, e.g. 'You are the devil's advocate: argue the other side.' (at most 8000 characters)"`
	Model        string  `json:"model,omitempty" jsonschema:"model id at the workspace agent's endpoint; empty uses its model"`
	Emoji        *string `json:"emoji,omitempty" jsonschema:"its avatar, one emoji; empty for the usual icon"`
}

// hostedAgents are the agents Handoff runs itself: the workspace's agent and, once that is set up (they
// use its model endpoint), the personas.
const hostedAgents = `(SELECT org_id, agent_id FROM triage_settings
	UNION SELECT ap.org_id, ap.agent_id FROM agent_personas ap JOIN triage_settings ts ON ts.org_id = ap.org_id)`

// hosted returns the ids of the active agents Handoff runs itself.
func (c *call) hosted() (map[string]bool, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT agent_id::text FROM `+hostedAgents+` h`)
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

// agentSettings is the model an agent Handoff runs uses, and its instructions. An empty agentID is the
// workspace's agent. pgx.ErrNoRows: it isn't one Handoff runs (any more).
func agentSettings(ctx context.Context, tx pgx.Tx, org, agentID string) (*triageSettings, string, error) {
	st := &triageSettings{OrgID: org}
	var instructions string
	err := tx.QueryRow(ctx, `SELECT h.agent_id::text, ts.base_url, coalesce(ap.model, ts.model), ts.credential, coalesce(ap.instructions, '')
		FROM triage_settings ts JOIN `+hostedAgents+` h ON h.org_id = ts.org_id
		LEFT JOIN agent_personas ap ON ap.org_id = h.org_id AND ap.agent_id = h.agent_id
		WHERE h.agent_id::text = coalesce(nullif($1, ''), ts.agent_id::text)`, agentID).
		Scan(&st.AgentID, &st.BaseURL, &st.Model, &st.Credential, &instructions)
	return st, instructions, err
}

// asker is the person an agent newly given a task would do it for: whoever assigned it, themselves or
// through their own assistant. Nobody when an agent hands work on by itself, so agents Handoff runs never
// set each other off in circles, or act with more than the agent that asked them may do.
func (c *call) asker(to *Member) *Member {
	switch {
	case to == nil || !to.IsAgent():
		return nil
	case !c.p.Member.IsAgent():
		return c.p.Member
	case c.p.personal && to.ID != c.p.Member.ID:
		return c.p.Owner
	}
	return nil
}

// asked are the agents Handoff runs that a person's message is for: the ones it mentions, or else the
// task's own agent. One that handed the task back always hears the answer.
func asked(hosted map[string]bool, mentioned []*Member, assignee, handedBack string) []string {
	var out []string
	for _, m := range mentioned {
		if hosted[m.ID] {
			out = append(out, m.ID)
		}
	}
	if len(out) == 0 && hosted[assignee] {
		out = append(out, assignee)
	}
	if handedBack != "" && !slices.Contains(out, handedBack) {
		out = append(out, handedBack)
	}
	return out
}

// handedBackBy is the agent that handed the task back for a person's input: the workspace's agent when
// Handoff no longer runs that one, or nobody when it runs none.
func (c *call) handedBackBy(taskID string, hosted map[string]bool) (string, error) {
	var id string
	err := c.tx.QueryRow(c.ctx, `SELECT actor_id::text FROM events WHERE task_id = $1 AND kind = 'updated' AND data ? 'waiting_on'
		ORDER BY id DESC LIMIT 1`, taskID).Scan(&id)
	if err == nil && hosted[id] {
		return id, nil
	}
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		err = c.tx.QueryRow(c.ctx, `SELECT agent_id::text FROM triage_settings`).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !hosted[id]) {
		return "", nil
	}
	return id, err
}

func (c *call) personas() ([]PersonaOut, error) {
	rows, err := c.tx.Query(c.ctx, `SELECT agent_id::text, instructions, coalesce(model, ''), updated_at FROM agent_personas`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonaOut{}
	for rows.Next() {
		var o PersonaOut
		var id string
		var at time.Time
		if err := rows.Scan(&id, &o.Instructions, &o.Model, &at); err != nil {
			return nil, err
		}
		if m := c.members[id]; m == nil || m.Status == "revoked" {
			continue
		}
		o.Agent, o.UpdatedAt = c.ref(id), ts(&at)
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b PersonaOut) int { return strings.Compare(a.Agent.Name, b.Agent.Name) })
	return out, rows.Err()
}

func (s *Service) ListPersonas(ctx context.Context, p *Principal, _ struct{}) (PersonasOut, error) {
	var out PersonasOut
	err := s.run(ctx, p, func(c *call) (err error) {
		out.Personas, err = c.personas()
		return err
	})
	return out, err
}

func (s *Service) SetPersona(ctx context.Context, p *Principal, in SetPersonaIn) (PersonaOut, error) {
	var out PersonaOut
	err := s.run(ctx, p, func(c *call) error {
		if !p.IsAdmin() {
			return errf(ErrForbidden, "only workspace admins can change personas")
		}
		m, err := c.resolveMember(in.Agent)
		if err != nil {
			return err
		}
		if !m.IsAgent() || m.Status != "active" {
			return errf(ErrInvalid, "%s is not an active agent", m.Name)
		}
		if !slices.Contains(m.Permissions.Actions, ActRead) || !slices.Contains(m.Permissions.Actions, ActUpdate) {
			return errf(ErrInvalid, "%s needs the read and update permissions to answer in chats", m.Name)
		}
		text := strings.TrimSpace(in.Instructions)
		if n := utf8.RuneCountInString(text); n == 0 || n > maxInstructions {
			return errf(ErrInvalid, "instructions must be 1-%d characters", maxInstructions)
		}
		var model *string
		if v := strings.TrimSpace(in.Model); len(v) > 200 {
			return errf(ErrInvalid, "model must be at most 200 characters")
		} else if v != "" {
			model = &v
		}
		if in.Emoji != nil {
			emoji, err := cleanEmoji(*in.Emoji)
			if err != nil {
				return err
			}
			if _, err := c.tx.Exec(c.ctx, `UPDATE members SET emoji = $2 WHERE id = $1`, m.ID, emoji); err != nil {
				return err
			}
			m.Emoji = emoji
		}
		var at time.Time
		if err := c.tx.QueryRow(c.ctx, `INSERT INTO agent_personas (org_id, agent_id, instructions, model, updated_by) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (org_id, agent_id) DO UPDATE SET instructions = $3, model = $4, updated_by = $5, updated_at = now()
			RETURNING updated_at`, p.Org.ID, m.ID, text, model, p.Member.ID).Scan(&at); err != nil {
			return err
		}
		out = PersonaOut{Agent: c.ref(m.ID), Instructions: text, Model: strings.TrimSpace(in.Model), UpdatedAt: ts(&at)}
		return c.event("", "persona_set", map[string]any{"agent_id": m.ID, "name": m.Name})
	})
	return out, err
}

// DeletePersona takes an agent's instructions away: it stays an agent, but Handoff no longer runs it.
func (s *Service) DeletePersona(ctx context.Context, p *Principal, in AgentIn) (PersonasOut, error) {
	var out PersonasOut
	err := s.run(ctx, p, func(c *call) error {
		if !p.IsAdmin() {
			return errf(ErrForbidden, "only workspace admins can change personas")
		}
		m, err := c.resolveMember(in.Agent)
		if err != nil {
			return err
		}
		tag, err := c.tx.Exec(c.ctx, `DELETE FROM agent_personas WHERE agent_id = $1`, m.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errf(ErrNotFound, "%s has no persona", m.Name)
		}
		if err := c.event("", "persona_removed", map[string]any{"agent_id": m.ID, "name": m.Name}); err != nil {
			return err
		}
		out.Personas, err = c.personas()
		return err
	})
	return out, err
}
