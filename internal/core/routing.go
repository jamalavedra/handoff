package core

import (
	"fmt"
	"slices"
	"strings"
)

// Routing rules: each agent can say in plain words what it takes on. When a new task has no owner and
// its text names nobody, triage shows the model the agents with a rule that can see the task's project
// and it picks at most one. The server checks the pick against the same list, then assigns the task the
// ordinary way, so notifications, webhooks, history and undo work as when a person assigns it.
// One message can hold several jobs: triage splits those off as tasks of their own, each routed the same way.

const maxTakesOn = 500

// AgentRule is an agent and what it takes on, for agents handing work to each other.
type AgentRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	TakesOn string `json:"takes_on"`
}

func rulesOf(ms []*Member) []AgentRule {
	out := make([]AgentRule, 0, len(ms))
	for _, m := range ms {
		out = append(out, AgentRule{ID: m.ID, Name: m.Name, TakesOn: m.TakesOn})
	}
	return out
}

// takers are the active agents with a rule, by name.
func (c *call) takers() []*Member {
	var out []*Member
	for _, m := range c.members {
		if m.IsAgent() && m.Status == "active" && m.TakesOn != "" {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b *Member) int {
		return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID)
	})
	return out
}

// takersFor are the takers that can see a project: triage may hand them its tasks.
func (c *call) takersFor(projectID string) []*Member {
	return slices.DeleteFunc(c.takers(), func(m *Member) bool {
		owner := c.members[m.OwnerID]
		return owner == nil || owner.Status != "active" || !slices.Contains(m.Permissions.Actions, ActRead) ||
			!seesProject(c.projects[projectID], owner, m)
	})
}

// taker is the agent the model picked, if it may take a task in the project. A name that isn't on the
// list, or that two agents on it share, is nobody.
func (c *call) taker(name, projectID string) *Member {
	var match *Member
	for _, m := range c.takersFor(projectID) {
		if strings.EqualFold(m.Name, strings.TrimSpace(name)) {
			if match != nil {
				return nil
			}
			match = m
		}
	}
	return match
}

// ownerless says whether triage may hand the task over: nobody is on it, and its owner, if any, is only
// the default (a task someone adds in the app is theirs), not one a person chose then or since.
func (c *call) ownerless(r *taskRow, explicit []string) (bool, error) {
	if slices.Contains(explicit, "assignee") || r.Status != "open" || claimActive(r) || (r.AssigneeID != "" && r.AssigneeID != r.CreatedBy) {
		return false, nil
	}
	var chosen bool
	err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE task_id = $1 AND kind = 'updated' AND data ? 'assignee')`, r.ID).Scan(&chosen)
	return !chosen, err
}

// requester is the person a task's work is done for: whoever made it, or had an agent make it.
func (c *call) requester(r *taskRow) *Member {
	for _, id := range []string{r.CreatedBy, r.OnBehalfOf} {
		if m := c.members[id]; m != nil && !m.IsAgent() && m.Status == "active" {
			return m
		}
	}
	return nil
}

// handedNote says who got the task and why, in one line.
func handedNote(to *Member, why string) string {
	why = strings.TrimRight(clip(oneLine(why), 160), ". ")
	if why == "" {
		why = "it takes on " + strings.TrimRight(clip(oneLine(to.TakesOn), 160), ". ")
	}
	return "Handed to " + to.Name + ": " + why + "."
}

const (
	splitPrefix = "split-" // external_id of a task triage split off another, which isn't split again
	maxSplit    = 9
)

// splitOff creates the other jobs a new task's text held, as its creator, so each is triaged and routed
// like any task they add. It returns their titles.
func (c *call) splitOff(r *taskRow, explicit, jobs []string) ([]string, error) {
	maker := c.members[r.CreatedBy]
	if maker == nil || maker.IsAgent() || maker.Status != "active" || r.Repeat != "" || strings.HasPrefix(r.ExternalID, splitPrefix) {
		return nil, nil
	}
	mc := *c
	mc.p = &Principal{Org: c.p.Org, Member: maker, Via: c.p.Via}
	mc.triage = true
	var titles []string
	for _, job := range jobs {
		job = clipBytes(oneLine(job), 300)
		if job == "" || len(titles) == maxSplit {
			continue
		}
		nt := NewTask{Title: job, ExternalID: fmt.Sprintf("%s%s-%d", splitPrefix, r.ID, len(titles)+1)}
		// What the creator chose for the whole message holds for each job in it.
		if slices.Contains(explicit, "project") {
			nt.Project = r.ProjectID
		}
		if slices.Contains(explicit, "assignee") {
			nt.Assignee = r.AssigneeID
		} else {
			mc.mine = r.AssigneeID == maker.ID
		}
		id, _, err := mc.createOne(nt)
		if err != nil {
			return nil, err
		}
		titles = append(titles, job)
		c.after = append(c.after, func() { c.s.enqueueTriage(c.p.Org.ID, id) })
	}
	return titles, nil
}

// startOn sets the workspace's own agent to work on a task triage handed to it; other agents hear of it
// through their inbox and webhook.
func (c *call) startOn(r *taskRow, agent *Member) error {
	var workspaceAgent string
	if err := c.tx.QueryRow(c.ctx, `SELECT agent_id::text FROM triage_settings`).Scan(&workspaceAgent); err != nil {
		return err
	}
	person := c.requester(r)
	if agent.ID != workspaceAgent || person == nil {
		return nil
	}
	return c.requestAgent("take_on", r.ID, nil, person)
}
