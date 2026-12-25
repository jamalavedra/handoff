package core_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

// person invites someone to the workspace and returns them signed in on the web.
func (e *env) person(t *testing.T, admin *core.Principal, email string) *core.Principal {
	t.Helper()
	if _, err := e.s.Invite(e.ctx, admin, core.InviteIn{Email: email}); err != nil {
		t.Fatal(err)
	}
	name, _, _ := strings.Cut(email, "@")
	m, err := e.s.MemberForLogin(e.ctx, admin.Org, email, name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.s.Principal(e.ctx, admin.Org, m.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) say(t *testing.T, p *core.Principal, in core.CommentIn) core.CommentOut {
	t.Helper()
	d, err := e.s.Comment(e.ctx, p, in)
	if err != nil {
		t.Fatal(err)
	}
	return last(t, d)
}

func TestEditComment(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "edits")
	bob := e.person(t, admin, "bob@edits.test")
	bot := e.agent(t, admin, "Acme Bot", nil)
	task := e.create(t, admin, core.NewTask{Title: "Plan the trip"})[0]
	orig := e.say(t, bob, core.CommentIn{ID: task.ID, Body: "Take the **night bus** or the train"})
	if orig.EditedAt != "" {
		t.Fatalf("new message marked edited: %+v", orig)
	}
	kept := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "this", ReplyTo: orig.ID, Quote: "the night bus"})
	dropped := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "or this", ReplyTo: orig.ID, Quote: "the train"})
	plain := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "ok", ReplyTo: orig.ID})

	edit := func(p *core.Principal, id, body string) (core.TaskDetailOut, error) {
		return e.s.EditComment(e.ctx, p, core.EditCommentIn{Comment: id, Body: body})
	}
	// Nobody else can: not even an admin, or the author's workspace's agents.
	for _, p := range []*core.Principal{admin, bot} {
		if _, err := edit(p, orig.ID, "pwned"); !core.IsCode(err, core.ErrForbidden) {
			t.Fatalf("%s edited bob's message: %v", p.Member.Name, err)
		}
	}
	for _, body := range []string{"", "  \n", strings.Repeat("x", 20001)} {
		if _, err := edit(bob, orig.ID, body); !core.IsCode(err, core.ErrInvalid) {
			t.Fatalf("edit to %d characters: %v", len(body), err)
		}
	}
	for _, id := range []string{"", "nope", "00000000-0000-0000-0000-000000000000"} {
		if _, err := edit(bob, id, "x"); !core.IsCode(err, core.ErrNotFound) {
			t.Fatalf("edit of %q: %v", id, err)
		}
	}
	// Saving the same text changes nothing.
	d, err := edit(bob, orig.ID, "Take the **night bus** or the train ")
	if err != nil || d.Comments[0].EditedAt != "" {
		t.Fatalf("unchanged text: %+v %v", d.Comments[0], err)
	}

	d, err = edit(bob, orig.ID, "Take the **night bus**, it's cheaper")
	if err != nil {
		t.Fatal(err)
	}
	if c := d.Comments[0]; c.Body != "Take the **night bus**, it's cheaper" || c.EditedAt == "" || c.CreatedAt != orig.CreatedAt {
		t.Fatalf("edited: %+v", c)
	}
	// Replies follow it: a quote that's still there stays, one that's gone gives way to the new start.
	want := map[string]string{kept.ID: "the night bus", dropped.ID: "Take the **night bus**, it's cheaper", plain.ID: "Take the **night bus**, it's cheaper"}
	for _, c := range d.Comments[1:] {
		if c.ReplyTo == nil || c.ReplyTo.Excerpt != want[c.ID] || c.ReplyTo.Quoted != (c.ID == kept.ID) {
			t.Fatalf("reply %q after the edit: %+v", c.Body, c.ReplyTo)
		}
	}
	// The history says it was edited, and its line for the message shows the new text.
	if ev := e.lastEvent(t, admin, task.ID, "comment_edited"); ev.Actor.ID != bob.Member.ID || ev.Data["comment_id"] != orig.ID {
		t.Fatalf("event: %+v", ev)
	}
	for _, ev := range d.Events {
		if strings.Contains(asJSON(t, ev), "or the train") {
			t.Fatalf("history keeps the old text: %+v", ev)
		}
	}
	// An agent edits its own message; a read-only one can't.
	mine := e.say(t, bot, core.CommentIn{ID: task.ID, Body: "On it"})
	if d, err := edit(bot, mine.ID, "Done"); err != nil || last(t, d).Body != "Done" {
		t.Fatalf("bot edits its own: %v", err)
	}
	reader := e.agent(t, admin, "Reader", &core.Permissions{Projects: []string{"*"}, Actions: []string{core.ActRead}})
	if _, err := edit(reader, mine.ID, "x"); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("read-only agent edited: %v", err)
	}
	// Nothing changes in the trash.
	if _, err := e.s.Trash(e.ctx, admin, core.TrashIn{ID: task.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := edit(bob, orig.ID, "x"); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("edit in the trash: %v", err)
	}
}

func TestEditNotifiesOnlyNewMentions(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "editping")
	bob, carol := e.person(t, admin, "bob@editping.test"), e.person(t, admin, "carol@editping.test")
	task := e.create(t, admin, core.NewTask{Title: "Ship it"})[0]
	b, c := "@"+bob.Member.Name, "@"+carol.Member.Name
	m := e.say(t, admin, core.CommentIn{ID: task.ID, Body: b + " please look"})
	edit := func(body string) {
		t.Helper()
		if _, err := e.s.EditComment(e.ctx, admin, core.EditCommentIn{Comment: m.ID, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	edit(b + " " + c + " please look today")
	if n := unread(t, e, bob); n.Unread != 1 || n.Notifications[0].Excerpt != b+" "+c+" please look today" {
		t.Fatalf("bob, mentioned from the start: %+v", n)
	}
	if n := unread(t, e, carol); n.Unread != 1 || n.Notifications[0].Kind != "mention" || n.Notifications[0].TaskID != task.ID {
		t.Fatalf("carol, newly mentioned: %+v", n)
	}
	// Taking a mention out and putting it back doesn't ring twice.
	edit("please look")
	edit(c + " please look")
	if n := unread(t, e, carol); n.Unread != 1 {
		t.Fatalf("carol, mentioned again: %+v", n)
	}
}

func TestDeleteComment(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "deletes")
	bob := e.person(t, admin, "bob@deletes.test")
	bot := e.agent(t, admin, "Acme Bot", nil)
	hook := e.agent(t, admin, "Watcher", nil)
	task := e.create(t, admin, core.NewTask{Title: "Plan the trip"})[0]
	secret := "the hunter2 password"
	orig := e.say(t, bot, core.CommentIn{ID: task.ID, Body: "@" + bob.Member.Name + " " + secret})
	quoted := e.say(t, bob, core.CommentIn{ID: task.ID, Body: "thanks", ReplyTo: orig.ID, Quote: secret})
	plain := e.say(t, bob, core.CommentIn{ID: task.ID, Body: "ok", ReplyTo: orig.ID})
	if n := unread(t, e, bob); len(n.Notifications) != 1 {
		t.Fatalf("before: %+v", n)
	}
	del := func(p *core.Principal, id string) (core.TaskDetailOut, error) {
		return e.s.DeleteComment(e.ctx, p, core.CommentIDIn{Comment: id})
	}
	// Bob isn't its author or an admin; agents only delete their own.
	if _, err := del(bob, orig.ID); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("bob deleted the bot's message: %v", err)
	}
	if _, err := del(hook, orig.ID); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("another agent deleted it: %v", err)
	}
	d, err := del(bot, orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != 2 || d.Comments[0].ID != quoted.ID || d.Comments[1].ID != plain.ID {
		t.Fatalf("still in the chat: %+v", d.Comments)
	}
	for _, c := range d.Comments {
		if r := c.ReplyTo; r == nil || !r.Deleted || r.Quoted || r.Excerpt != "Message deleted" {
			t.Fatalf("reply to it: %+v", r)
		}
	}
	// Its text is nowhere to be read: the task, lists, inbox, activity or the change feed.
	tasks, err1 := e.s.SearchTasks(e.ctx, bob, core.SearchTasksIn{})
	act, err2 := e.s.Activity(e.ctx, bob, core.ActivityIn{})
	feed, err3 := e.s.WhatChanged(e.ctx, bob, core.WhatChangedIn{})
	if err1 != nil || err2 != nil || err3 != nil {
		t.Fatal(err1, err2, err3)
	}
	for name, v := range map[string]any{"get_task": d, "search": tasks, "inbox": unread(t, e, bob), "activity": act, "what_changed": feed} {
		if s := asJSON(t, v); strings.Contains(s, "hunter2") {
			t.Fatalf("%s still shows it: %s", name, s)
		}
	}
	if n := unread(t, e, bob); len(n.Notifications) != 0 {
		t.Fatalf("notification left: %+v", n)
	}
	if ev := e.lastEvent(t, admin, task.ID, "comment_deleted"); ev.Actor.ID != bot.Member.ID || ev.Data["comment_id"] != orig.ID {
		t.Fatalf("event: %+v", ev)
	}
	// It's gone for good: no edits, reactions, replies or second deletion.
	if _, err := del(bot, orig.ID); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	if _, err := e.s.EditComment(e.ctx, bot, core.EditCommentIn{Comment: orig.ID, Body: "back"}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("edited after: %v", err)
	}
	if _, err := e.s.React(e.ctx, bob, core.ReactIn{Comment: orig.ID, Emoji: "👍"}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("reacted after: %v", err)
	}
	if _, err := e.s.Comment(e.ctx, bob, core.CommentIn{ID: task.ID, Body: "x", ReplyTo: orig.ID}); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("replied after: %v", err)
	}
	// An admin can delete anyone's.
	if d, err := del(admin, quoted.ID); err != nil || len(d.Comments) != 1 {
		t.Fatalf("admin: %v", err)
	}
}

// A message in a project someone can't see doesn't exist for them, whatever they try.
func TestCommentChangesFollowVisibility(t *testing.T) {
	e := setup(t)
	admin := e.org(t, "editpriv")
	bob := e.person(t, admin, "bob@editpriv.test")
	other := e.org(t, "elsewhere")
	if _, err := e.s.CreateProject(e.ctx, admin, core.CreateProjectIn{Name: "Board", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	task := e.create(t, admin, core.NewTask{Title: "Pay", Project: "Board"})[0]
	c := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "numbers"})
	for _, p := range []*core.Principal{bob, other} {
		if _, err := e.s.EditComment(e.ctx, p, core.EditCommentIn{Comment: c.ID, Body: "x"}); !core.IsCode(err, core.ErrNotFound) || strings.Contains(err.Error(), task.ID) {
			t.Fatalf("%s edit: %v", p.Member.Name, err)
		}
		if _, err := e.s.DeleteComment(e.ctx, p, core.CommentIDIn{Comment: c.ID}); !core.IsCode(err, core.ErrNotFound) || strings.Contains(err.Error(), task.ID) {
			t.Fatalf("%s delete: %v", p.Member.Name, err)
		}
	}
}

func TestEditAsksAgentAndDeleteCallsItOff(t *testing.T) {
	model, reqs := scriptedModel(t, say("At 23:10."))
	e, admin, bot := assistantEnv(t, model, "editask")
	task := e.create(t, admin, core.NewTask{Title: "Plan the trip"})[0]
	waitTriage(t, e, admin, task.ID)
	gone := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "my pin is hunter2"})
	if _, err := e.s.DeleteComment(e.ctx, admin, core.CommentIDIn{Comment: gone.ID}); err != nil {
		t.Fatal(err)
	}
	c := e.say(t, admin, core.CommentIn{ID: task.ID, Body: "when does the bus leave?"})
	if _, err := e.s.EditComment(e.ctx, admin, core.EditCommentIn{Comment: c.ID, Body: "@Acme Bot when does the bus leave?"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		d, err := e.s.GetTask(e.ctx, admin, core.TaskIDIn{ID: task.ID})
		if err != nil {
			t.Fatal(err)
		}
		if l := last(t, d); l.Author.ID == bot.Member.ID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent never answered the edited message")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if s := asJSON(t, reqs()); !strings.Contains(s, "@Acme Bot when does the bus leave?") || strings.Contains(s, "hunter2") {
		t.Fatalf("what the model read: %s", s)
	}
	// A request still waiting when its message is deleted is called off.
	var state string
	err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(e.ctx, `INSERT INTO comments (org_id, task_id, author_id, body) VALUES ($1, $2, $3, 'never mind') RETURNING id::text`,
			admin.Org.ID, task.ID, admin.Member.ID).Scan(&id); err != nil {
			return err
		}
		gone.ID = id
		_, err := tx.Exec(e.ctx, `INSERT INTO chat_replies (org_id, comment_id, task_id, author_id, kind) VALUES ($1, $2::uuid, $3, $4, 'reply')`,
			admin.Org.ID, id, task.ID, admin.Member.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DeleteComment(e.ctx, admin, core.CommentIDIn{Comment: gone.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.DB.InOrg(e.ctx, admin.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT state FROM chat_replies WHERE comment_id::text = $1`, gone.ID).Scan(&state)
	}); err != nil || state != "done" {
		t.Fatalf("request after deletion: %q %v", state, err)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
