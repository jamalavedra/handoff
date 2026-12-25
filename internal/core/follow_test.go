package core_test

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/core"
)

func (e *env) follow(t *testing.T, p *core.Principal, task, project, mode string) {
	t.Helper()
	if _, err := e.s.Follow(e.ctx, p, core.FollowIn{Task: task, Project: project, Mode: mode}); err != nil {
		t.Fatal(err)
	}
}

// news is what's unread in p's inbox, oldest first, as "kind: excerpt"; reading it clears it.
func (e *env) news(t *testing.T, p *core.Principal) string {
	t.Helper()
	in, err := e.s.Inbox(e.ctx, p, core.InboxIn{Unread: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := range in.Notifications {
		n := in.Notifications[len(in.Notifications)-1-i]
		out = append(out, n.Kind+": "+n.Excerpt)
	}
	if _, err := e.s.MarkRead(e.ctx, p, core.MarkReadIn{All: true}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, " | ")
}

func TestFollow(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	project := e.project(t, joan, "Launch", "company")
	ts := e.create(t, joan, core.NewTask{Title: "Deck", Project: project}, core.NewTask{Title: "Site", Project: project})
	deck, site := ts[0].ID, ts[1].ID
	update := func(id, title string) {
		t.Helper()
		if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: id, Title: &title}); err != nil {
			t.Fatal(err)
		}
	}
	update(deck, "Deck 1")
	if got := e.news(t, ana); got != "" {
		t.Errorf("before following: %s", got)
	}
	e.follow(t, ana, deck, "", "follow")
	update(deck, "Deck 2")
	update(site, "Site 2")
	c := e.say(t, joan, core.CommentIn{ID: deck, Body: "Ready"})
	e.say(t, joan, core.CommentIn{ID: deck, Body: "@Ana look"})
	if _, err := e.s.React(e.ctx, joan, core.ReactIn{Comment: c.ID, Emoji: "👍"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.UpdateTask(e.ctx, ana, core.UpdateTaskIn{ID: deck, Title: ptr("Her own")}); err != nil {
		t.Fatal(err)
	}
	if got := e.news(t, ana); got != "followed: Changed it: title | followed: Ready | mention: @Ana look" {
		t.Errorf("following a task: %s", got)
	}
	// A deleted message leaves no copy in anyone's inbox.
	c = e.say(t, joan, core.CommentIn{ID: deck, Body: "The password is…"})
	if _, err := e.s.DeleteComment(e.ctx, joan, core.CommentIDIn{Comment: c.ID}); err != nil {
		t.Fatal(err)
	}
	if got := e.news(t, ana); strings.Contains(got, "password") {
		t.Errorf("a deleted message: %s", got)
	}

	// The project: every task in it, new ones and notes too. A task's own setting wins.
	e.follow(t, ana, "", "Launch", "follow")
	e.follow(t, ana, deck, "", "mute")
	update(deck, "Deck 3")
	update(site, "Site 3")
	e.create(t, joan, core.NewTask{Title: "Ads", Project: project}, core.NewTask{Title: "Elsewhere"})
	if _, err := e.s.CreateNote(e.ctx, joan, core.CreateNoteIn{Project: project, Title: "Plan"}); err != nil {
		t.Fatal(err)
	}
	e.say(t, joan, core.CommentIn{ID: deck, Body: "@Ana even so"})
	if got := e.news(t, ana); got != "followed: Changed it: title | followed: Added it | followed: Added it | mention: @Ana even so" {
		t.Errorf("following a project with one task muted: %s", got)
	}
	out, err := e.s.ListFollows(e.ctx, ana, struct{}{})
	if err != nil || len(out.Follows) != 2 {
		t.Errorf("follows: %+v %v", out, err)
	}
	e.follow(t, ana, "", project, "")
	update(site, "Site 4")
	if got := e.news(t, ana); got != "" {
		t.Errorf("after unfollowing: %s", got)
	}
}

func TestMuteQuietsTheChangedMarker(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	task := e.create(t, joan, core.NewTask{Title: "Noisy"})[0]
	unseen := func() bool {
		t.Helper()
		if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: task.ID, Priority: ptr(1)}); err != nil {
			t.Fatal(err)
		}
		out, err := e.s.SearchTasks(e.ctx, ana, core.SearchTasksIn{})
		if err != nil || len(out.Tasks) != 1 {
			t.Fatal(out, err)
		}
		return out.Tasks[0].Unseen
	}
	if !unseen() {
		t.Error("no marker to begin with")
	}
	e.follow(t, ana, "", "Inbox", "mute")
	if unseen() {
		t.Error("marked in a muted project")
	}
	e.follow(t, ana, task.ID, "", "follow")
	if !unseen() {
		t.Error("a followed task in a muted project lost its marker")
	}
}

func TestFollowOnlyWhatYouCanSee(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	private := e.project(t, joan, "Board", "private")
	secret := e.create(t, joan, core.NewTask{Title: "Secret", Project: private})[0]
	open := e.create(t, joan, core.NewTask{Title: "Open"})[0]
	for _, in := range []core.FollowIn{{Task: secret.ID, Mode: "follow"}, {Project: private, Mode: "follow"}, {Project: "Board", Mode: "mute"}} {
		if _, err := e.s.Follow(e.ctx, ana, in); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	for _, in := range []core.FollowIn{{Mode: "follow"}, {Task: open.ID, Project: "Inbox", Mode: "follow"}, {Task: open.ID, Mode: "watch"}} {
		if _, err := e.s.Follow(e.ctx, ana, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	bot := e.agent(t, joan, "Bot", nil)
	if _, err := e.s.Follow(e.ctx, bot, core.FollowIn{Task: open.ID, Mode: "follow"}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("an agent followed: %v", err)
	}
	// A followed task that moves out of sight takes its news with it.
	e.follow(t, ana, open.ID, "", "follow")
	if _, err := e.s.UpdateTask(e.ctx, joan, core.UpdateTaskIn{ID: open.ID, Project: private}); err != nil {
		t.Fatal(err)
	}
	e.say(t, joan, core.CommentIn{ID: open.ID, Body: "now hidden"})
	if got := e.news(t, ana); got != "" {
		t.Errorf("news of a hidden task: %s", got)
	}
	// A guest's message reaches followers, though the guest knows no projects.
	shared := e.create(t, joan, core.NewTask{Title: "Shared"})[0]
	gil := e.guest(t, joan, shared.ID, "gil@out.test")
	e.follow(t, ana, "", "Inbox", "follow")
	e.say(t, gil, core.CommentIn{ID: shared.ID, Body: "Hi from outside"})
	if got := e.news(t, ana); got != "followed: Hi from outside" {
		t.Errorf("a guest's message: %s", got)
	}
}

type mailed struct{ to, subject, body, headers string }

func TestDailyEmail(t *testing.T) {
	e := setup(t)
	e.s.Cfg.Secret = []byte("test secret")
	var sent []mailed
	e.s.SendMail = func(to, subject, body string, headers ...string) error {
		sent = append(sent, mailed{to, subject, body, strings.Join(headers, "\n")})
		return nil
	}
	round := func() []mailed {
		sent = nil
		e.s.SendDigests(e.ctx)
		return sent
	}
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	// A timezone where it's about noon, and one where it's about two in the morning.
	zone := func(hour int) string {
		t.Helper()
		for _, z := range []string{"Etc/GMT+11", "Etc/GMT+8", "Etc/GMT+5", "Etc/GMT+2", "Etc/GMT-1", "Etc/GMT-4", "Etc/GMT-7", "Etc/GMT-10", "Etc/GMT-13"} {
			loc, err := time.LoadLocation(z)
			if err != nil {
				t.Fatal(err)
			}
			if h := time.Now().In(loc).Hour(); h >= hour-1 && h <= hour+2 {
				return z
			}
		}
		t.Fatal("no such timezone")
		return ""
	}
	setZone := func(z string) {
		t.Helper()
		if _, err := e.s.SetTimezone(e.ctx, ana, core.SetTimezoneIn{Timezone: z}); err != nil {
			t.Fatal(err)
		}
	}
	setZone(zone(12))
	e.create(t, joan, core.NewTask{Title: "Deck", Assignee: "Ana"})
	yesterday := func() {
		e.exec(t, ana, `UPDATE notification_settings SET digest_at = now() - interval '1 day' WHERE member_id = $1`, ana.Member.ID)
	}
	if got := round(); len(got) != 0 {
		t.Fatalf("sent without being turned on: %+v", got)
	}
	if out, err := e.s.SetNotificationSettings(e.ctx, ana, core.SetNotificationSettingsIn{Digest: ptr(true)}); err != nil || !out.Digest {
		t.Fatal(out, err)
	}
	if got := round(); len(got) != 0 {
		t.Errorf("sent on the day it was turned on: %+v", got)
	}
	e.exec(t, ana, `UPDATE notifications SET created_at = now() - interval '1 hour'`)
	yesterday()
	setZone(zone(3))
	if got := round(); len(got) != 0 {
		t.Errorf("sent at night: %+v", got)
	}
	setZone(zone(12))
	got := round()
	if len(got) != 1 || got[0].to != "ana@acme.test" || got[0].subject != "1 unread thing in acme" || !strings.Contains(got[0].body, "Admin acme gave you “Deck”") {
		t.Fatalf("the email: %+v", got)
	}
	if again := round(); len(again) != 0 {
		t.Errorf("sent twice in a day: %+v", again)
	}
	e.exec(t, ana, `UPDATE notifications SET created_at = now() - interval '2 days'`)
	yesterday()
	if again := round(); len(again) != 0 {
		t.Errorf("sent with nothing new: %+v", again)
	}
	// One click stops it, and only with the signed link, and only hers.
	link := regexp.MustCompile(`<(\S+)>`).FindStringSubmatch(got[0].headers)
	u, err := url.Parse(link[1])
	if err != nil || !strings.Contains(got[0].headers, "List-Unsubscribe-Post: List-Unsubscribe=One-Click") {
		t.Fatalf("headers: %s", got[0].headers)
	}
	m, sig := u.Query().Get("m"), u.Query().Get("s")
	for _, x := range [][2]string{{m, ""}, {m, "forged"}, {joan.Member.ID, sig}} {
		if err := e.s.StopDigest(e.ctx, ana.Org, x[0], x[1]); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%v: %v", x, err)
		}
	}
	if err := e.s.StopDigest(e.ctx, ana.Org, m, sig); err != nil {
		t.Fatal(err)
	}
	e.create(t, joan, core.NewTask{Title: "More", Assignee: "Ana"})
	yesterday()
	if again := round(); len(again) != 0 {
		t.Errorf("sent after unsubscribing: %+v", again)
	}
}
