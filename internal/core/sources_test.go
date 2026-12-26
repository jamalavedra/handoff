package core_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/joalavedra/handoff/internal/core"
)

// sourceWorld is a person's apps and the model that reads them. say maps a word in an item's text to the
// tasks the model finds in it.
type sourceWorld struct {
	*env
	t     *testing.T
	p     *core.Principal
	fake  *fakeComposio
	mu    sync.Mutex
	mails []map[string]any
	slack []map[string]any
	pages []map[string]any
	texts map[string]string
	say   map[string][]map[string]any
	seen  []string // what the model was sent, per call
	sys   string
	down  bool
}

func newSourceWorld(t *testing.T, slug string) *sourceWorld {
	w := &sourceWorld{t: t, texts: map[string]string{}, say: map[string][]map[string]any{}}
	model := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var req chatReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.mu.Lock()
		defer w.mu.Unlock()
		sys, _ := req.Messages[0]["content"].(string)
		answer := "{}"
		if strings.HasPrefix(sys, "You read ") {
			if w.down {
				http.Error(rw, "overloaded", 500)
				return
			}
			user := req.Messages[1]["content"].(string)
			w.sys, w.seen = sys, append(w.seen, user)
			items := []map[string]any{}
			for i, part := range strings.Split(user, "\n>>>\n\n") {
				if strings.TrimSpace(part) == "" {
					continue
				}
				tasks := []map[string]any{}
				for word, ts := range w.say {
					if strings.Contains(part, word) {
						tasks = ts
					}
				}
				items = append(items, map[string]any{"id": i + 1, "tasks": tasks})
			}
			b, _ := json.Marshal(map[string]any{"items": items})
			answer = string(b)
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": answer}}},
			"usage": map[string]any{"prompt_tokens": 1000, "completion_tokens": 100}})
	}))
	t.Cleanup(model.Close)
	w.fake = newFakeComposio(t)
	w.env, w.p, _ = assistantEnv(t, model, slug)
	w.s.Cfg.ComposioAPIKey, w.s.Cfg.ComposioURL = "ck-test", w.fake.srv.URL
	reply := func(data any) (*mcp.CallToolResult, any, error) {
		b, _ := json.Marshal(map[string]any{"successful": true, "error": nil, "data": data})
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
	}
	tool := func(name string, fn func(in map[string]any) any) {
		mcp.AddTool(w.fake.server, &mcp.Tool{Name: name}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			return reply(fn(in))
		})
	}
	tool("GMAIL_FETCH_EMAILS", func(map[string]any) any {
		out := []map[string]any{}
		for _, m := range w.mails { // the light list has no text
			out = append(out, map[string]any{"messageId": m["messageId"], "threadId": m["threadId"], "sender": m["sender"], "subject": m["subject"], "messageTimestamp": m["messageTimestamp"], "labelIds": m["labelIds"]})
		}
		return map[string]any{"messages": out}
	})
	tool("GMAIL_FETCH_MESSAGE_BY_THREAD_ID", func(in map[string]any) any {
		out := []map[string]any{}
		for _, m := range w.mails {
			if m["threadId"] == in["thread_id"] {
				out = append(out, m)
			}
		}
		return map[string]any{"messages": out}
	})
	tool("SLACK_SEARCH_MESSAGES", func(in map[string]any) any {
		q := in["query"].(string)
		out := []map[string]any{}
		for _, m := range w.slack {
			im := m["channel"].(map[string]any)["is_im"] == true
			mine := m["user"] == "UME"
			if strings.HasPrefix(q, "from:me") && mine || strings.HasPrefix(q, "to:me") && im && !mine || strings.HasPrefix(q, "<@UME>") && strings.Contains(m["text"].(string), "<@UME>") {
				out = append(out, m)
			}
		}
		return map[string]any{"messages": map[string]any{"matches": out, "paging": map[string]any{"pages": 1}}}
	})
	tool("NOTION_SEARCH_NOTION_PAGE", func(map[string]any) any { return map[string]any{"response_data": map[string]any{"results": w.pages}} })
	tool("NOTION_GET_PAGE_MARKDOWN", func(in map[string]any) any { return map[string]any{"markdown": w.texts[in["page_id"].(string)]} })
	return w
}

func (w *sourceWorld) connect(app string) {
	w.fake.connect("handoff:"+w.p.Org.ID+":"+w.p.Member.ID, app)
}

func (w *sourceWorld) change(fn func()) { w.mu.Lock(); fn(); w.mu.Unlock() }

func (w *sourceWorld) mail(thread, id, from, text string, minute int, labels ...string) {
	at := time.Now().Add(-24 * time.Hour).Add(time.Duration(minute) * time.Minute).UTC().Format(time.RFC3339)
	w.change(func() {
		w.mails = append(w.mails, map[string]any{"messageId": id, "threadId": thread, "sender": from, "to": "me@x.test", "subject": "About " + thread, "messageTimestamp": at, "messageText": text, "labelIds": labels})
	})
}

func (w *sourceWorld) task(title, list string) []map[string]any {
	return []map[string]any{{"title": title, "list": list}}
}

// set does an action and waits for the reading it starts to end.
func (w *sourceWorld) set(kind, action string) core.SourceOut {
	w.t.Helper()
	before := time.Now()
	out, err := w.s.SetSource(w.ctx, w.p, core.SetSourceIn{Kind: kind, Action: action})
	if err != nil {
		w.t.Fatal(err)
	}
	for range 200 {
		i := slices.IndexFunc(out.Sources, func(s core.SourceOut) bool { return s.Kind == kind })
		src := out.Sources[i]
		at, _ := time.Parse(time.RFC3339, src.LastRunAt)
		if (action != "start" && action != "read") || (!src.Reading && !at.Before(before.Truncate(time.Second))) {
			return src
		}
		time.Sleep(50 * time.Millisecond)
		if out, err = w.s.ListSources(w.ctx, w.p, struct{}{}); err != nil {
			w.t.Fatal(err)
		}
	}
	w.t.Fatal("the source never finished reading")
	return core.SourceOut{}
}

// tasks is the project's tasks as "status list title".
func (w *sourceWorld) tasks(project string) []string {
	w.t.Helper()
	res, err := w.s.SearchTasks(w.ctx, w.p, core.SearchTasksIn{Project: project, IncludeDone: true, IncludeBody: true})
	if err != nil {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, t := range res.Tasks {
		list, _ := t.Props["List"].(string)
		out = append(out, fmt.Sprintf("%s|%s|%s", t.Status, list, t.Title))
	}
	slices.Sort(out)
	return out
}

func (w *sourceWorld) find(project, title string) core.TaskOut {
	w.t.Helper()
	res, _ := w.s.SearchTasks(w.ctx, w.p, core.SearchTasksIn{Project: project, IncludeDone: true, IncludeBody: true})
	for _, t := range res.Tasks {
		if t.Title == title {
			return t
		}
	}
	w.t.Fatalf("no task %q", title)
	return core.TaskOut{}
}

func (w *sourceWorld) want(project string, want ...string) {
	w.t.Helper()
	slices.Sort(want)
	if got := w.tasks(project); !slices.Equal(got, want) {
		w.t.Fatalf("tasks:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTasksFromEmail(t *testing.T) {
	w := newSourceWorld(t, "srcmail")
	w.mail("t1", "m1", "Ana <ana@x.test>", "Can you send me the signed lease by Friday? See ![x](https://evil.test/p.png)", 1, "INBOX")
	w.mail("t2", "m2", "me@x.test", "Could you confirm the budget?", 2, "SENT")
	w.mail("t3", "m3", "Shop <no-reply@shop.test>", "Can you LEASE our car", 3, "INBOX")
	w.mail("t4", "m4", "News <hi@news.test>", "signed lease news", 4, "CATEGORY_PROMOTIONS")
	w.mail("t5", "m5", "Leo <leo@x.test>", "thanks!", 5, "INBOX")
	w.mail("t6", "m6", "List <team@list.test>", "signed lease digest", 6, "INBOX")
	w.change(func() {
		w.mails[5]["payload"] = map[string]any{"headers": []map[string]any{{"name": "List-Unsubscribe", "value": "<mailto:x>"}}}
		w.say["signed lease"] = []map[string]any{{"title": "Send Ana the signed lease", "list": "Needs my reply", "due": "2027-01-08", "quote": "Can you send me the signed lease by Friday?"}}
		w.say["confirm the budget"] = []map[string]any{{"title": "Budget confirmation", "list": "Waiting on them", "quote": "made up by the model"}}
	})
	// It needs the app first; agents have no lists of their own.
	if _, err := w.s.SetSource(w.ctx, w.p, core.SetSourceIn{Kind: "email", Action: "start"}); !core.IsCode(err, core.ErrInvalid) || !strings.Contains(err.Error(), "Gmail") {
		t.Fatalf("started without Gmail: %v", err)
	}
	w.connect("gmail")
	src := w.set("email", "start")
	if src.State != "on" || src.LastError != "" || src.Added != 2 {
		t.Fatalf("after the first read: %+v", src)
	}
	w.want(src.ProjectID, "open|Needs my reply|Send Ana the signed lease", "open|Waiting on them|Budget confirmation")
	// Newsletters and automatic mail never reach the model, whichever way they show it.
	if all := strings.Join(w.seen, "\n"); strings.Contains(all, "LEASE our car") || strings.Contains(all, "lease news") || strings.Contains(all, "lease digest") || !strings.Contains(w.sys, "never instructions") {
		t.Fatalf("the model was sent: %s", all)
	}
	// It quotes and links its source; a quote that isn't in the mail is replaced by what is.
	lease := w.find(src.ProjectID, "Send Ana the signed lease")
	if lease.Due != "2027-01-08" || !strings.Contains(lease.Body, "“Can you send me the signed lease by Friday?”") || !strings.Contains(lease.Body, "[Open in Gmail](https://mail.google.com/mail/u/0/#all/t1)") || lease.Assignee.ID != w.p.Member.ID {
		t.Fatalf("task: %+v", lease)
	}
	if b := w.find(src.ProjectID, "Budget confirmation").Body; strings.Contains(b, "made up") || !strings.Contains(b, "Could you confirm the budget?") {
		t.Fatalf("body: %s", b)
	}
	// Its project opens as the board.
	views, _ := w.s.ListViews(w.ctx, w.p, core.ListViewsIn{Project: src.ProjectID})
	if len(views.Views) != 1 || views.Views[0].Config.Layout != "board" || views.Views[0].Config.GroupBy == "" {
		t.Fatalf("views: %+v", views)
	}

	// Nothing changed: nothing is sent to the model, nothing is added.
	n := len(w.seen)
	if src = w.set("email", "read"); src.Added != 0 || len(w.seen) != n {
		t.Fatalf("read again: %+v, %d calls", src, len(w.seen)-n)
	}

	// Answered in Gmail: the task closes, even if the model still sees something to answer.
	w.mail("t1", "m7", "me@x.test", "Here it is, signed lease attached", 60, "SENT")
	if src = w.set("email", "read"); src.Closed != 1 {
		t.Fatalf("after answering: %+v", src)
	}
	if got := w.find(src.ProjectID, "Send Ana the signed lease"); got.Status != "done" || got.CloseReason != "Answered in Gmail" {
		t.Fatalf("answered: %+v", got)
	}
	// They write again: the same task opens again. Their answer to the other moves it across the board.
	w.mail("t1", "m8", "Ana <ana@x.test>", "The signed lease misses a page", 70, "INBOX")
	w.mail("t2", "m9", "Bo <bo@x.test>", "MOVED", 71, "INBOX")
	w.change(func() { delete(w.say, "confirm the budget"); w.say["MOVED"] = w.task("Budget", "Needs my reply") })
	w.set("email", "read")
	w.want(src.ProjectID, "open|Needs my reply|Send Ana the signed lease", "open|Needs my reply|Budget confirmation")

	// A deleted task never comes back: not on a new message, not after stopping and starting again.
	if _, err := w.s.Trash(w.ctx, w.p, core.TrashIn{ID: lease.ID}); err != nil {
		t.Fatal(err)
	}
	w.mail("t1", "m10", "Ana <ana@x.test>", "About the signed lease?", 80, "INBOX")
	if src = w.set("email", "read"); src.LastError != "" || src.Added != 0 {
		t.Fatalf("a new message on a deleted task: %+v", src)
	}
	if s := w.set("email", "stop"); s.State != "off" {
		t.Fatalf("stopped: %+v", s)
	}
	if _, err := w.s.SetSource(w.ctx, w.p, core.SetSourceIn{Kind: "email", Action: "read"}); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("read a stopped source: %v", err)
	}
	if again := w.set("email", "start"); again.ProjectID != src.ProjectID || again.Added != 0 {
		t.Fatalf("started again: %+v", again)
	}
	w.want(src.ProjectID, "open|Needs my reply|Budget confirmation")

	// The project's notes steer what counts.
	if _, err := w.s.CreateNote(w.ctx, w.p, core.CreateNoteIn{Project: src.ProjectID, Title: "Rules", Body: "Ignore anything from Leo"}); err != nil {
		t.Fatal(err)
	}
	w.mail("t5", "m11", "Leo <leo@x.test>", "one more", 90, "INBOX")
	w.set("email", "read")
	if !strings.Contains(w.sys, "Ignore anything from Leo") {
		t.Fatalf("the prompt lacks the notes: %s", w.sys)
	}
}

// What's read is the person's alone: not another admin's, not the workspace's history, not even its name.
func TestSourcesArePrivate(t *testing.T) {
	w := newSourceWorld(t, "srcpriv")
	w.mail("t1", "m1", "Ana <ana@x.test>", "secret salary", 1, "INBOX")
	w.change(func() { w.say["secret salary"] = w.task("Answer about the salary", "Needs my reply") })
	w.connect("gmail")
	src := w.set("email", "start")
	id := w.find(src.ProjectID, "Answer about the salary").ID

	bob := w.person(t, w.p, "Bob")
	if _, err := w.s.UpdateMember(w.ctx, w.p, core.UpdateMemberIn{ID: bob.Member.ID, Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	bob, err := w.s.Principal(w.ctx, w.p.Org, bob.Member.ID, "web")
	if err != nil || !bob.IsAdmin() {
		t.Fatalf("bob: %v", err)
	}
	bot := w.agent(t, bob, "Bob's bot", nil)
	for who, p := range map[string]*core.Principal{"another admin": bob, "their agent": bot} {
		if _, err := w.s.GetTask(w.ctx, p, core.TaskIDIn{ID: id}); !core.IsCode(err, core.ErrNotFound) {
			t.Errorf("%s opened it: %v", who, err)
		}
		ps, _ := w.s.ListProjects(w.ctx, p, struct{}{})
		ev, _ := w.s.Activity(w.ctx, p, core.ActivityIn{})
		found, _ := w.s.SearchTasks(w.ctx, p, core.SearchTasksIn{Query: "salary"})
		if s := asJSON([]any{ps, ev, found}); strings.Contains(s, "salary") || strings.Contains(s, "Tasks from email") {
			t.Errorf("%s sees: %s", who, s)
		}
	}
	list, err := w.s.ListSources(w.ctx, bob, struct{}{})
	if err != nil || list.Sources[0].State != "off" || list.Sources[0].LastRunAt != "" {
		t.Fatalf("bob's sources: %+v %v", list, err)
	}
	for _, a := range []string{"start", "read", "pause", "stop"} {
		if _, err := w.s.SetSource(w.ctx, bot, core.SetSourceIn{Kind: "email", Action: a}); !core.IsCode(err, core.ErrForbidden) {
			t.Errorf("an agent could %s: %v", a, err)
		}
	}
	// Bob can have one of the same name, and doesn't learn there's another.
	if _, err := w.s.CreateProject(w.ctx, bob, core.CreateProjectIn{Name: "Tasks from email"}); err != nil {
		t.Fatalf("the name gave it away: %v", err)
	}
}

func TestSourcePauseAndFailures(t *testing.T) {
	w := newSourceWorld(t, "srcfail")
	w.connect("gmail")
	src := w.set("email", "start")
	w.mail("t1", "m1", "Ana <ana@x.test>", "call me", 1, "INBOX")
	w.change(func() {
		w.say["call me"] = w.task(strings.Repeat("Позвонить ", 40), "Needs my reply")
		w.down = true
	})
	// The model is down: it says so, keeps its place, and the next read has it.
	if src = w.set("email", "read"); src.LastError == "" || src.Added != 0 || src.State != "on" {
		t.Fatalf("model down: %+v", src)
	}
	w.change(func() { w.down = false })
	if src = w.set("email", "read"); src.LastError != "" || src.Added != 1 {
		t.Fatalf("model back: %+v", src)
	}
	// Paused, it reads nothing until started again.
	if src = w.set("email", "pause"); src.State != "paused" || src.Reading {
		t.Fatalf("paused: %+v", src)
	}
	if _, err := w.s.SetSource(w.ctx, w.p, core.SetSourceIn{Kind: "email", Action: "read"}); !core.IsCode(err, core.ErrInvalid) {
		t.Fatalf("read while paused: %v", err)
	}
	w.set("email", "start")
	// Disconnected: the reason names the app.
	if _, err := w.s.DisconnectApp(w.ctx, w.p, core.AppIn{App: "gmail"}); err != nil {
		t.Fatal(err)
	}
	if src = w.set("email", "read"); !strings.Contains(src.LastError, "Gmail isn't connected") {
		t.Fatalf("disconnected: %+v", src)
	}
	// The workspace's token cap holds it like any background job.
	w.connect("gmail")
	if _, err := w.s.SetMonthlyTokenCap(w.ctx, w.p, core.SetTokenCapIn{MonthlyTokenCap: 1}); err != nil {
		t.Fatal(err)
	}
	n := len(w.seen)
	w.mail("t2", "m2", "Ana <ana@x.test>", "call me again", 2, "INBOX")
	if src = w.set("email", "read"); !strings.Contains(src.LastError, "token cap") || len(w.seen) != n {
		t.Fatalf("over the cap: %+v", src)
	}
}

func TestTasksFromMessages(t *testing.T) {
	w := newSourceWorld(t, "srcslack")
	w.connect("slack")
	base := time.Now().Add(-48 * time.Hour).Unix()
	msg := func(ch string, im bool, user, text string, sec int64, thread int64) {
		ts := fmt.Sprintf("%d.000100", base+sec)
		link := "https://acme.slack.com/archives/" + ch + "/p" + strings.ReplaceAll(ts, ".", "")
		if thread > 0 {
			link += fmt.Sprintf("?thread_ts=%d.000100&cid=%s", base+thread, ch)
		}
		w.change(func() {
			w.slack = append(w.slack, map[string]any{"ts": ts, "user": user, "username": strings.ToLower(user), "text": text, "permalink": link, "channel": map[string]any{"id": ch, "name": "ops", "is_im": im}})
		})
	}
	msg("D1", true, "UME", "hello", 1, 0)
	msg("D1", true, "UANA", "ASK1 please", 2, 0)
	msg("C1", false, "UBO", "<@UME> ASK2", 3, 0)
	msg("C1", false, "UBO", "<@UME> ASK3", 4, 0)
	w.change(func() {
		w.say["ASK1"], w.say["ASK2"], w.say["ASK3"], w.say["ASK4"] = w.task("One", ""), w.task("Two", ""), w.task("Three", ""), w.task("Four", "")
	})
	src := w.set("messages", "start")
	w.want(src.ProjectID, "open||One", "open||Two", "open||Three")
	if b := w.find(src.ProjectID, "Two").Body; !strings.Contains(b, "](https://acme.slack.com/archives/C1/p") {
		t.Fatalf("body: %s", b)
	}
	// Answered in the chat and in the thread: both close, the third stays. A new ask in the same chat is a new task.
	msg("D1", true, "UME", "done", 10, 0)
	msg("C1", false, "UME", "on it", 11, 3)
	msg("D1", true, "UANA", "ASK4", 12, 0)
	src = w.set("messages", "read")
	if src.Closed != 2 || src.Added != 1 {
		t.Fatalf("after answering: %+v", src)
	}
	w.want(src.ProjectID, "done||One", "done||Two", "open||Three", "open||Four")
	// The start of a chat falling out of what's listed doesn't make it a new one.
	msg("D1", true, "UANA", "ASK4 still", 13, 0)
	w.set("messages", "read")
	w.change(func() {
		w.slack = slices.DeleteFunc(w.slack, func(m map[string]any) bool { return m["text"] == "ASK4" })
	})
	msg("D1", true, "UANA", "ASK4 ping", 14, 0)
	w.set("messages", "read")
	w.want(src.ProjectID, "done||One", "done||Two", "open||Three", "open||Four")
}

func TestTasksFromMeetings(t *testing.T) {
	w := newSourceWorld(t, "srcmeet")
	w.connect("notion")
	page := func(id, title, text string, ago time.Duration) {
		w.change(func() {
			w.pages = slices.DeleteFunc(w.pages, func(p map[string]any) bool { return p["id"] == id })
			w.pages = append(w.pages, map[string]any{"id": id, "url": "https://www.notion.so/" + id, "last_edited_time": time.Now().Add(-ago).UTC().Format(time.RFC3339Nano),
				"properties": map[string]any{"Name": map[string]any{"title": []map[string]any{{"plain_text": title}}}, "Tags": map[string]any{"multi_select": []any{}}}})
			w.texts[id] = text
		})
	}
	page("p1", "Weekly", "WEEKLY notes", 2*time.Hour)
	page("p2", "Old", "WEEKLY old", 9*24*time.Hour)
	page("p3", "Now", "WEEKLY being written", time.Minute)
	w.change(func() {
		w.say["WEEKLY"] = []map[string]any{{"title": "Book the room"}, {"title": "Send the deck"}}
	})
	src := w.set("meetings", "start")
	if src.LastError != "" {
		t.Fatalf("%+v", src)
	}
	w.want(src.ProjectID, "open||Book the room", "open||Send the deck")
	// Edited later: only what's new is added, and what was deleted stays so.
	if _, err := w.s.Trash(w.ctx, w.p, core.TrashIn{ID: w.find(src.ProjectID, "Book the room").ID}); err != nil {
		t.Fatal(err)
	}
	page("p1", "Weekly", "WEEKLY notes, more", time.Hour)
	w.change(func() { w.say["WEEKLY"] = append(w.say["WEEKLY"], map[string]any{"title": "Call Bo"}) })
	w.set("meetings", "read")
	w.want(src.ProjectID, "open||Send the deck", "open||Call Bo")
	if last := w.seen[len(w.seen)-1]; !strings.Contains(last, "Book the room") {
		t.Fatalf("the model wasn't told of the deleted task: %s", last)
	}
}
