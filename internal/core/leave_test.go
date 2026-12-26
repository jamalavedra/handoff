package core_test

import (
	"testing"

	"github.com/joalavedra/handoff/internal/auth"
	"github.com/joalavedra/handoff/internal/core"
)

func TestHandOverOnLeaving(t *testing.T) {
	e, admin := quietEnv(t, "leave", false)
	ana, bo := e.person(t, admin, "Ana"), e.person(t, admin, "Bo")
	bot := e.agent(t, ana, "Ana's bot", nil)
	key := auth.NewToken(auth.APIKeyPrefix)
	if _, err := e.s.CreateAPIKey(e.ctx, ana, bot.Member.ID, key); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetWebhook(e.ctx, ana, core.SetWebhookIn{Agent: bot.Member.ID, URL: "https://ana.example/hook"}); err != nil {
		t.Fatal(err)
	}
	e.project(t, ana, "Hers", "private")
	ts := e.create(t, ana, core.NewTask{Title: "Weekly report", Repeat: "weekly", Assignee: "Ana's bot"}, core.NewTask{Title: "One-off", Assignee: "Ana's bot"},
		core.NewTask{Title: "Diary", Repeat: "daily", Project: "Hers", Assignee: "Ana's bot"})
	made := e.create(t, bot, core.NewTask{Title: "Made by the bot", Repeat: "daily", Assignee: "Ana's bot"})[0].ID
	gil := e.guest(t, admin, ts[1].ID, "gil@out.test")
	for _, to := range []string{ana.Member.ID, bot.Member.ID, gil.Member.ID, "nobody"} {
		if _, err := e.s.UpdateMember(e.ctx, admin, core.UpdateMemberIn{ID: ana.Member.ID, Remove: true, HandTo: to}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("handed to %s: %v", to, err)
		}
	}
	if _, err := e.s.UpdateMember(e.ctx, bo, core.UpdateMemberIn{ID: ana.Member.ID, Remove: true, HandTo: bo.Member.ID}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("a member took someone's agents: %v", err)
	}
	if _, err := e.s.Principal(e.ctx, admin.Org, ana.Member.ID, "web"); err != nil {
		t.Fatalf("a refused removal removed her: %v", err)
	}
	out, err := e.s.UpdateMember(e.ctx, admin, core.UpdateMemberIn{ID: ana.Member.ID, Remove: true, HandTo: bo.Member.ID})
	if err != nil {
		t.Fatal(err)
	}
	if h := out.Handed; h == nil || h.To.ID != bo.Member.ID || h.Agents != 1 || h.Automations != 2 || h.Hidden != 1 {
		t.Fatalf("handed: %+v", out.Handed)
	}
	p, err := e.s.Principal(e.ctx, admin.Org, bot.Member.ID, "mcp")
	if err != nil || p.Owner.ID != bo.Member.ID {
		t.Fatalf("the bot: %+v %v", p, err)
	}
	// Ana may still have the key.
	if _, err := (&auth.Store{DB: e.s.DB}).APIKeyMember(e.ctx, admin.Org.ID, key); err == nil {
		t.Error("the old key still works")
	}
	ms, err := e.s.ListMembers(e.ctx, bo, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms.Members {
		if m.ID == bot.Member.ID && m.Webhook != nil && m.Webhook.URL != "" {
			t.Error("her server still hears of its tasks")
		}
	}
	for _, id := range []string{ts[0].ID, made} {
		if got := e.task(t, bo, id).Task; got.CreatedBy.ID != bo.Member.ID || got.OnBehalfOf != nil || got.Orphaned {
			t.Errorf("%s: by %+v for %+v, orphaned %v", got.Title, got.CreatedBy, got.OnBehalfOf, got.Orphaned)
		}
	}
	if got := e.task(t, bo, ts[1].ID).Task; got.CreatedBy.ID != ana.Member.ID {
		t.Error("an ordinary task changed hands")
	}
	if _, err := e.s.GetTask(e.ctx, bo, core.TaskIDIn{ID: ts[2].ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("Bo sees her private project: %v", err)
	}
	if got := e.task(t, admin, ts[2].ID).Task; !got.Orphaned {
		t.Error("what stayed behind isn't marked")
	}
}

func TestTakeOverAutomation(t *testing.T) {
	e, admin := quietEnv(t, "takeover", false)
	shared := e.agent(t, admin, "Acme Bot", nil)
	enable(t, e, admin, "Acme Bot")
	ana, bo := e.person(t, admin, "Ana"), e.person(t, admin, "Bo")
	e.agent(t, ana, "Ana's bot", nil)
	ts := e.create(t, ana, core.NewTask{Title: "Digest", Repeat: "daily", Due: "2020-01-01", Assignee: "Acme Bot"},
		core.NewTask{Title: "Hers", Repeat: "daily", Assignee: "Ana's bot"}, core.NewTask{Title: "Chore", Repeat: "daily", Assignee: "Bo"})
	digest := core.TaskIDIn{ID: ts[0].ID}
	if _, err := e.s.TakeOverAutomation(e.ctx, bo, digest); !core.IsCode(err, core.ErrConflict) {
		t.Errorf("took over a running one: %v", err)
	}
	if _, err := e.s.UpdateMember(e.ctx, admin, core.UpdateMemberIn{ID: ana.Member.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, admin, `UPDATE tasks SET paused = true WHERE id = $1`, digest.ID) // as its next run finds it
	if !e.task(t, bo, digest.ID).Task.Orphaned || e.task(t, bo, ts[2].ID).Task.Orphaned {
		t.Error("orphaned is for what an agent ran for her")
	}
	if _, err := e.s.TakeOverAutomation(e.ctx, shared, digest); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("an agent took it over: %v", err)
	}
	out, err := e.s.TakeOverAutomation(e.ctx, bo, digest)
	if err != nil || out.Task.Orphaned || out.Task.Paused || out.Task.CreatedBy.ID != bo.Member.ID || out.Task.Assignee.ID != shared.Member.ID {
		t.Fatalf("%+v %v", out.Task, err)
	}
	if e.s.DeliverWebhooks(e.ctx); takeOns(t, e, admin, digest.ID) != 1 {
		t.Error("it doesn't run")
	}
	// Her own agent went with her: the workspace's agent steps in.
	if out, err = e.s.TakeOverAutomation(e.ctx, bo, core.TaskIDIn{ID: ts[1].ID}); err != nil || out.Task.Assignee.ID != shared.Member.ID {
		t.Errorf("%+v %v", out.Task.Assignee, err)
	}
	hidden := e.create(t, admin, core.NewTask{Title: "Secret", Repeat: "daily", Assignee: "Acme Bot", Project: e.project(t, admin, "Board", "private")})[0].ID
	if _, err := e.s.TakeOverAutomation(e.ctx, bo, core.TaskIDIn{ID: hidden}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("one he can't see: %v", err)
	}
}
