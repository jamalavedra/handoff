package core

import (
	"context"
	"encoding/json"
	"slices"
)

// An agent answers in a task's chat for one person, but everyone who can open the task reads it. So
// there it works only with what all of them can see, not with everything that person can.

// readersSee are the projects that everyone who sees the given one also sees.
func (s *Service) readersSee(ctx context.Context, p *Principal, project string) (map[string]bool, error) {
	out := map[string]bool{}
	err := s.run(ctx, p, func(c *call) error {
		var readers []*Member
		for _, m := range c.members {
			if !m.IsAgent() && m.Status != "revoked" && m.Role != roleGuest && seesProject(c.projects[project], m, m) {
				readers = append(readers, m)
			}
		}
		for id, pr := range c.projects {
			out[id] = !slices.ContainsFunc(readers, func(m *Member) bool { return !seesProject(pr, m, m) })
		}
		return nil
	})
	return out, err
}

// guestChatTools are all an agent has while guests can read its chat: they work on that task alone.
var guestChatTools = []string{"get_task", "update_task", "close_task", "comment", "add_todos", "update_todo", "remove_todo"}

func (a *assistantRun) toolDefs() []map[string]any {
	defs := append(slices.Clip(assistantToolDefs), extToolDefs(a.ext)...)
	defs = append(defs, blockToolDefs...)
	if a.task != "" {
		defs = append(defs, askPersonDef)
	}
	if !a.guests {
		return defs
	}
	return slices.DeleteFunc(slices.Clone(defs), func(d map[string]any) bool {
		name, _ := d["function"].(map[string]any)["name"].(string)
		return !a.guestMayRead(name)
	})
}

func (a *assistantRun) guestMayRead(tool string) bool {
	return tool == "ask_person" || slices.Contains(guestChatTools, tool) ||
		slices.ContainsFunc(blockPlugins, func(b blockPlugin) bool { return b.tool == tool && slices.Contains(guestBlocks, b.kind) })
}

// offLimits refuses a call that would bring anything but the shared task into a chat guests read. A todo
// is named by its own id, which the agent only has from that task.
func (a *assistantRun) offLimits(tool string, raw json.RawMessage) bool {
	if !a.guests {
		return false
	}
	if !a.guestMayRead(tool) {
		return true
	}
	if !slices.Contains(guestChatTools, tool) || tool == "update_todo" || tool == "remove_todo" {
		return false
	}
	var in struct {
		ID string `json:"id"`
	}
	return json.Unmarshal(raw, &in) != nil || in.ID != a.task
}
