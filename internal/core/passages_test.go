package core_test

import (
	"strings"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

func TestCommentOnAPassage(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	body := "## The plan\n\nWe **launch** on [Friday](https://x.test/friday), then:\n- write the _post_\n- send it\n1. relax\n\n```js\nconst año = 1\n```"
	task := e.create(t, joan, core.NewTask{Title: "Launch", Body: body})[0]
	c := e.say(t, joan, core.CommentIn{ID: task.ID, Body: "Why then?", Passage: "launch on  Friday,", Before: "The plan We"})
	if p := c.Passage; p == nil || p.Text != "launch on Friday," || p.Before != "The plan We" || p.Changed {
		t.Fatalf("%+v", p)
	}
	// Selected across bullets, code and formatting, as it reads on screen.
	for _, sel := range []string{"then:\nwrite the post\nsend it", "send it\nrelax\nconst año = 1", "The plan"} {
		if c := e.say(t, joan, core.CommentIn{ID: task.ID, Body: "x", Passage: sel}); c.Passage == nil || c.Passage.Changed {
			t.Errorf("%q: %+v", sel, c.Passage)
		}
	}
	for _, bad := range []string{"never written", "—", "x.test", strings.Repeat("launch ", 100)} {
		if _, err := e.s.Comment(e.ctx, joan, core.CommentIn{ID: task.ID, Body: "x", Passage: bad}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
	// It says so once the text has changed, and stops when it's put back.
	changed := func(text string) bool {
		t.Helper()
		if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: task.ID, Body: &text, BodyMode: "replace", Confirm: true}); err != nil {
			t.Fatal(err)
		}
		return e.task(t, joan, task.ID).Comments[0].Passage.Changed
	}
	if !changed("We launch on Monday, then rest") || !changed("") || changed("Yes: we LAUNCH on *Friday*") {
		t.Error("changed is wrong")
	}
	// A guest reads the passage too: it's from the text they see.
	gil := e.guest(t, joan, task.ID, "gil@out.test")
	if p := e.task(t, gil, task.ID).Comments[0].Passage; p == nil || p.Text != "launch on Friday," {
		t.Errorf("guest: %+v", p)
	}
	if c := e.say(t, gil, core.CommentIn{ID: task.ID, Body: "Hm", Passage: "Friday"}); c.Passage == nil {
		t.Error("a guest's passage is lost")
	}
}

func TestNoteComments(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	ana, bo := e.person(t, joan, "Ana"), e.person(t, joan, "Bo")
	e.device(t, ana, "ios", iphone, "")
	bot := e.agent(t, joan, "Bot", nil)
	note := func(project string) string {
		t.Helper()
		n, err := e.s.CreateNote(e.ctx, joan, core.CreateNoteIn{Project: project, Title: "Pricing", Body: "We charge **ten euros** a month."})
		if err != nil {
			t.Fatal(err)
		}
		return n.Note.ID
	}
	open := note("Inbox")
	secret := note(e.project(t, joan, "Board", "private"))
	d, err := e.s.CommentNote(e.ctx, joan, core.CommentNoteIn{Note: open, Body: "@Ana and @Bot: too much?", Passage: "ten euros a month"})
	if err != nil || len(d.Comments) != 1 || d.Comments[0].Passage.Text != "ten euros a month" || d.Comments[0].Author.ID != joan.Member.ID {
		t.Fatalf("%+v %v", d.Comments, err)
	}
	in, err := e.s.Inbox(e.ctx, ana, core.InboxIn{Unread: true})
	if err != nil || len(in.Notifications) != 1 || in.Notifications[0].NoteID != open || in.Notifications[0].TaskID != "" || in.Notifications[0].TaskTitle != "Pricing" {
		t.Fatalf("inbox: %+v %v", in, err)
	}
	if got := f.take(e); len(got) != 1 || got[0].body != "Pricing\n@Ana and @Bot: too much?" || got[0].task != "" || got[0].kind != "mention" {
		t.Errorf("push: %+v", got)
	}
	if in, err := e.s.Inbox(e.ctx, bot, core.InboxIn{}); err != nil || len(in.Notifications) != 0 {
		t.Errorf("an agent was set on a note: %+v %v", in, err)
	}
	if out, err := e.s.MarkRead(e.ctx, ana, core.MarkReadIn{Note: open}); err != nil || out.Unread != 0 {
		t.Errorf("read: %+v %v", out, err)
	}
	if _, err := e.s.CommentNote(e.ctx, joan, core.CommentNoteIn{Note: secret, Body: "@Ana"}); err != nil {
		t.Fatal(err)
	}
	if got := e.news(t, ana); got != "" {
		t.Errorf("heard about a note she can't see: %s", got)
	}
	if _, err := e.s.CommentNote(e.ctx, ana, core.CommentNoteIn{Note: secret, Body: "x"}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("commented on a hidden note: %v", err)
	}
	hidden, err := e.s.GetNote(e.ctx, joan, core.NoteIDIn{ID: secret})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DeleteNoteComment(e.ctx, ana, core.CommentIDIn{Comment: hidden.Comments[0].ID}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("deleted on a hidden note: %v", err)
	}
	for _, in := range []core.CommentNoteIn{{Note: open}, {Note: open, Body: "x", Passage: "twenty euros"}} {
		if _, err := e.s.CommentNote(e.ctx, joan, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := e.s.UpdateNote(e.ctx, joan, core.UpdateNoteIn{ID: open, Body: ptr("We charge nothing.")}); err != nil {
		t.Fatal(err)
	}
	if d, err = e.s.GetNote(e.ctx, joan, core.NoteIDIn{ID: open}); err != nil || !d.Comments[0].Passage.Changed {
		t.Errorf("changed: %+v %v", d.Comments, err)
	}
	// Taken back, it's gone from inboxes too. Only its author or an admin can.
	d, err = e.s.CommentNote(e.ctx, ana, core.CommentNoteIn{Note: open, Body: "@Bo secret"})
	if err != nil {
		t.Fatal(err)
	}
	last := core.CommentIDIn{Comment: d.Comments[1].ID}
	if _, err := e.s.DeleteNoteComment(e.ctx, bo, last); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("Bo deleted Ana's: %v", err)
	}
	if d, err = e.s.DeleteNoteComment(e.ctx, ana, last); err != nil || len(d.Comments) != 1 {
		t.Errorf("%+v %v", d.Comments, err)
	}
	if got := e.news(t, bo); got != "" {
		t.Errorf("the deleted comment is in his inbox: %s", got)
	}
	globex := e.org(t, "globex")
	if _, err := e.s.CommentNote(e.ctx, globex, core.CommentNoteIn{Note: open, Body: "x"}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("another workspace: %v", err)
	}
}
