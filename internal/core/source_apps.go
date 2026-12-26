package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What each source reads, through the person's own Composio session: first a light list of what there is,
// then the text of only what's new.

const (
	sourcePages    = 10 // pages of 100 in one listing
	sourceMessages = 8  // of a thread, the latest, shown to the model
)

// appReader calls an app's tools and decodes what they answer.
type appReader struct {
	s        *Service
	sessions extSessions
	server   connServer
}

func (a *appReader) call(ctx context.Context, tool string, args map[string]any, out any) error {
	app := appName(appOfTool(tool))
	raw, _ := json.Marshal(args)
	text, err := a.s.externalText(ctx, a.sessions, extTool{conn: app, tool: tool, server: a.server}, raw)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errf(ErrInvalid, "%s", clip(noURL(err), 200))
	}
	var res struct {
		Successful *bool           `json:"successful"`
		Error      any             `json:"error"`
		Data       json.RawMessage `json:"data"`
	}
	if json.Unmarshal([]byte(text), &res) != nil {
		return errf(ErrInvalid, "%s: %s", app, cmp.Or(clip(oneLine(text), 200), "no answer"))
	}
	if msg, _ := res.Error.(string); msg != "" || (res.Successful != nil && !*res.Successful) {
		return errf(ErrInvalid, "%s: %s", app, cmp.Or(clip(oneLine(msg), 200), "it refused the request"))
	}
	// Some tools still wrap what the app said once more.
	var inner struct {
		Response json.RawMessage `json:"response_data"`
	}
	if json.Unmarshal(res.Data, &inner) == nil && len(inner.Response) > 0 {
		res.Data = inner.Response
	}
	if json.Unmarshal(res.Data, out) != nil {
		return errf(ErrInvalid, "%s answered in a form Handoff can't read", app)
	}
	return nil
}

// fetch lists what the source's connected apps have since then. note is what the person should know
// about a listing that had to stop short.
func (r *sourceRun) fetch(ctx context.Context, since time.Time) ([]*sourceItem, string, error) {
	a, toolkits, err := r.s.sessionToolkits(ctx, r.p)
	if err != nil {
		return nil, "", err
	}
	on := func(app string) bool {
		return slices.ContainsFunc(toolkits, func(t composioToolkit) bool { return t.Slug == app && t.active() })
	}
	if !slices.ContainsFunc(r.d.apps, on) {
		return nil, "", errf(ErrInvalid, "%s isn't connected any more. Connect it again to go on.", appNames(r.d.apps))
	}
	ar := &appReader{s: r.s, sessions: r.sessions, server: r.s.appServer(r.p.Member.ID, a.mcpURL)}
	switch r.d.kind {
	case "email":
		return ar.emails(ctx, r.p.Member.Name, since)
	case "messages":
		items, note, err := ar.messages(ctx, r.p.Member.Name, since)
		return r.sameRun(items), note, err
	}
	var items []*sourceItem
	var note string
	if on("notion") {
		if items, note, err = ar.pages(ctx, since); err != nil {
			return nil, "", err
		}
	}
	if on("googlecalendar") {
		events, n, err := ar.events(ctx, since)
		if err != nil {
			return nil, "", err
		}
		items, note = append(items, events...), cmp.Or(note, n)
	}
	return items, note, nil
}

// ---- email ----

type gmailMessage struct {
	ID      string   `json:"messageId"`
	Thread  string   `json:"threadId"`
	Sender  string   `json:"sender"`
	To      string   `json:"to"`
	Subject string   `json:"subject"`
	At      string   `json:"messageTimestamp"`
	Text    string   `json:"messageText"`
	Labels  []string `json:"labelIds"`
	Payload struct {
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
	} `json:"payload"`
}

func (m gmailMessage) sent() bool { return slices.Contains(m.Labels, "SENT") }

var automaticSender = regexp.MustCompile(`(?i)(no[-_.]?reply|do[-_.]?not[-_.]?reply|mailer-daemon|postmaster|notifications?@|newsletter|bounces?@)`)

// automatic says whether a mail was sent by a machine or to a list: Gmail's own sorting, the sender's
// address, and the headers such mail carries (RFC 3834, RFC 2369, RFC 2919).
func (m gmailMessage) automatic() bool {
	for _, l := range []string{"CATEGORY_PROMOTIONS", "CATEGORY_SOCIAL", "CATEGORY_FORUMS", "CATEGORY_UPDATES"} {
		if slices.Contains(m.Labels, l) {
			return true
		}
	}
	if automaticSender.MatchString(m.Sender) {
		return true
	}
	for _, h := range m.Payload.Headers {
		v := strings.ToLower(strings.TrimSpace(h.Value))
		switch strings.ToLower(h.Name) {
		case "list-unsubscribe", "list-id":
			return true
		case "auto-submitted":
			return v != "no"
		case "precedence":
			if v == "bulk" || v == "list" || v == "junk" {
				return true
			}
		}
	}
	return false
}

func (a *appReader) emails(ctx context.Context, me string, since time.Time) ([]*sourceItem, string, error) {
	threads := map[string][]gmailMessage{}
	token, note := "", ""
	for page := 0; ; page++ {
		if page == sourcePages {
			note = fmt.Sprintf("There was a lot of email: only the newest %d messages were read.", sourcePages*100)
			break
		}
		args := map[string]any{"query": "after:" + since.UTC().Format("2006/01/02") + " -in:chats -in:drafts -in:spam -in:trash", "max_results": 100, "verbose": false}
		if token != "" {
			args["page_token"] = token
		}
		var out struct {
			Messages []gmailMessage `json:"messages"`
			Next     string         `json:"nextPageToken"`
		}
		if err := a.call(ctx, "GMAIL_FETCH_EMAILS", args, &out); err != nil {
			return nil, "", err
		}
		for _, m := range out.Messages {
			if m.ID != "" {
				t := cmp.Or(m.Thread, m.ID)
				threads[t] = append(threads[t], m)
			}
		}
		if token = out.Next; token == "" {
			break
		}
	}
	var items []*sourceItem
	for id, ms := range threads {
		// One they wrote in is a conversation, whatever else is in it.
		if !slices.ContainsFunc(ms, gmailMessage.sent) && !slices.ContainsFunc(ms, func(m gmailMessage) bool { return !m.automatic() }) {
			continue
		}
		it := &sourceItem{key: id, app: "Gmail", url: "https://mail.google.com/mail/u/0/#all/" + url.PathEscape(id)}
		it.fromEmails(ms, me)
		it.load = func(it *sourceItem) (bool, error) {
			var out struct {
				Messages []gmailMessage `json:"messages"`
			}
			if err := a.call(ctx, "GMAIL_FETCH_MESSAGE_BY_THREAD_ID", map[string]any{"thread_id": id}, &out); err != nil {
				return false, err
			}
			stamp := it.stamp
			it.fromEmails(out.Messages, me)
			it.stamp = stamp // of what was listed: anything newer is listed next time
			return !slices.ContainsFunc(out.Messages, gmailMessage.sent) && slices.ContainsFunc(out.Messages, gmailMessage.automatic), nil
		}
		items = append(items, it)
	}
	newestFirst(items)
	return items, note, nil
}

func (it *sourceItem) fromEmails(ms []gmailMessage, me string) {
	ms = slices.DeleteFunc(slices.Clone(ms), func(m gmailMessage) bool { return slices.Contains(m.Labels, "DRAFT") })
	if len(ms) == 0 {
		return
	}
	slices.SortStableFunc(ms, func(x, y gmailMessage) int { return cmp.Compare(x.At, y.At) })
	latest := ms[len(ms)-1]
	it.stamp, it.mine = latest.At+" "+latest.ID, latest.sent()
	it.title, it.who, it.when = cmp.Or(ms[0].Subject, latest.Subject), latest.Sender, latest.At
	if it.mine {
		it.who = "To " + latest.To
	}
	if t, err := time.Parse(time.RFC3339, latest.At); err == nil {
		it.when = t.Format("2 Jan 2006")
	}
	var b strings.Builder
	it.last = latest.Text
	for _, m := range ms[max(0, len(ms)-sourceMessages):] {
		who := m.Sender
		if m.sent() {
			who = me + " (the person this is for)"
		}
		fmt.Fprintf(&b, "From: %s\nTo: %s\nDate: %s\n%s\n\n", who, m.To, m.At, clip(m.Text, 2000))
	}
	it.text = b.String()
}

func newestFirst(items []*sourceItem) {
	slices.SortFunc(items, func(x, y *sourceItem) int { return cmp.Compare(y.stamp, x.stamp) })
}

// ---- messages ----

type slackMessage struct {
	TS        string `json:"ts"`
	Text      string `json:"text"`
	User      string `json:"user"`
	Username  string `json:"username"`
	Permalink string `json:"permalink"`
	Channel   struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		IM   bool   `json:"is_im"`
	} `json:"channel"`
}

func (a *appReader) searchSlack(ctx context.Context, query string) ([]slackMessage, bool, error) {
	var all []slackMessage
	for page := 1; page <= sourcePages/2; page++ {
		var out struct {
			Messages struct {
				Matches []slackMessage `json:"matches"`
				Paging  struct {
					Pages int `json:"pages"`
				} `json:"paging"`
			} `json:"messages"`
		}
		if err := a.call(ctx, "SLACK_SEARCH_MESSAGES", map[string]any{"query": query, "count": 100, "page": page, "sort": "timestamp", "sort_dir": "desc"}, &out); err != nil {
			return nil, false, err
		}
		all = append(all, out.Messages.Matches...)
		if page >= out.Messages.Paging.Pages {
			return all, false, nil
		}
	}
	return all, true, nil
}

// directChat starts the key of a stretch of a direct chat, which isn't a thread of its own.
const directChat = "dm/"

// messages are the direct messages and mentions they got, with what they wrote back. A thread is one item.
// A direct chat never ends, so there each stretch of messages until they answer is one.
func (a *appReader) messages(ctx context.Context, me string, since time.Time) ([]*sourceItem, string, error) {
	after := " after:" + since.UTC().AddDate(0, 0, -1).Format("2006-01-02") // that day itself isn't included
	mine, cut1, err := a.searchSlack(ctx, "from:me"+after)
	if err != nil {
		return nil, "", err
	}
	direct, cut2, err := a.searchSlack(ctx, "to:me"+after)
	if err != nil {
		return nil, "", err
	}
	myID, cut3 := "", false
	var mentions []slackMessage
	if len(mine) > 0 {
		// Slack has no search for mentions of oneself without the id, which their own messages tell.
		if myID = mine[0].User; myID != "" {
			if mentions, cut3, err = a.searchSlack(ctx, "<@"+myID+">"+after); err != nil {
				return nil, "", err
			}
		}
	}
	note := ""
	if cut1 || cut2 || cut3 {
		note = "There were a lot of messages: only the newest were read."
	}
	groups := map[string][]slackMessage{}
	seen := map[string]bool{}
	for _, m := range slices.Concat(mine, direct, mentions) {
		id := m.Channel.ID + ":" + m.TS
		if m.TS == "" || m.Channel.ID == "" || seen[id] {
			continue
		}
		seen[id] = true
		root := cmp.Or(threadOf(m.Permalink), m.TS)
		if m.Channel.IM && root == m.TS {
			root = "" // the chat itself
		}
		groups[m.Channel.ID+":"+root] = append(groups[m.Channel.ID+":"+root], m)
	}
	var items []*sourceItem
	for key, ms := range groups {
		slices.SortFunc(ms, func(x, y slackMessage) int { return cmp.Compare(x.TS, y.TS) })
		stretches := [][]slackMessage{ms}
		if strings.HasSuffix(key, ":") {
			stretches = nil
			for i, m := range ms {
				if i == 0 || (ms[i-1].User == myID && m.User != myID) {
					stretches = append(stretches, nil)
				}
				stretches[len(stretches)-1] = append(stretches[len(stretches)-1], m)
			}
		}
		for _, ms := range stretches {
			theirs := slices.DeleteFunc(slices.Clone(ms), func(m slackMessage) bool { return m.User == myID || m.User == "" || m.User == "USLACKBOT" })
			if len(theirs) == 0 {
				continue
			}
			k := key
			if strings.HasSuffix(key, ":") {
				k = directChat + key + theirs[0].TS
			}
			items = append(items, slackItem(k, ms, theirs, myID, me))
		}
	}
	newestFirst(items)
	return items, note, nil
}

func threadOf(permalink string) string {
	u, err := url.Parse(permalink)
	if err != nil {
		return ""
	}
	return u.Query().Get("thread_ts")
}

func slackItem(key string, ms, theirs []slackMessage, myID, me string) *sourceItem {
	latest, asked := ms[len(ms)-1], theirs[len(theirs)-1]
	it := &sourceItem{key: key, stamp: latest.TS, app: "Slack", mine: latest.User == myID, who: cmp.Or(asked.Username, asked.User), last: asked.Text}
	if u, err := url.Parse(asked.Permalink); err == nil && strings.HasSuffix(u.Hostname(), ".slack.com") {
		it.url = asked.Permalink
	}
	if !asked.Channel.IM && asked.Channel.Name != "" {
		it.title = "#" + asked.Channel.Name
	}
	var b strings.Builder
	for _, m := range ms[max(0, len(ms)-2*sourceMessages):] {
		who := cmp.Or(m.Username, m.User)
		if m.User == myID {
			who = me + " (the person this is for)"
		}
		fmt.Fprintf(&b, "%s: %s\n", who, clip(m.Text, 1000))
	}
	it.text = b.String()
	return it
}

// sameRun gives a stretch of a direct chat the key it was first read under: once its first messages are
// older than what's listed, it would otherwise look like a new one.
func (r *sourceRun) sameRun(items []*sourceItem) []*sourceItem {
	for _, it := range items {
		if !strings.HasPrefix(it.key, directChat) {
			continue
		}
		channel, first, _ := strings.Cut(it.key, ":")
		for key, seen := range r.known {
			if ch, from, _ := strings.Cut(key, ":"); ch == channel && from <= first && first <= seen.stamp {
				it.key = key
				break
			}
		}
	}
	return items
}

// ---- meetings ----

func (a *appReader) pages(ctx context.Context, since time.Time) ([]*sourceItem, string, error) {
	var out struct {
		Results []struct {
			ID         string `json:"id"`
			URL        string `json:"url"`
			Edited     string `json:"last_edited_time"`
			Properties map[string]struct {
				Title []struct {
					Text string `json:"plain_text"`
				} `json:"title"`
			} `json:"properties"`
		} `json:"results"`
	}
	if err := a.call(ctx, "NOTION_SEARCH_NOTION_PAGE", map[string]any{"query": "", "filter_value": "page", "timestamp": "last_edited_time", "direction": "descending", "page_size": 100}, &out); err != nil {
		return nil, "", err
	}
	var items []*sourceItem
	note := ""
	for i, p := range out.Results {
		edited, err := time.Parse(time.RFC3339, p.Edited)
		// Notes still being written wait for the next run.
		if err != nil || edited.Before(since) || time.Since(edited) < 10*time.Minute {
			continue
		}
		if i == 99 {
			note = "A lot of pages changed: only the 100 changed last were read."
		}
		it := &sourceItem{key: p.ID, stamp: p.Edited, app: "Notion", url: p.URL, when: edited.Format("2 Jan 2006")}
		for _, prop := range p.Properties {
			for _, t := range prop.Title {
				it.title += t.Text
			}
		}
		it.load = func(it *sourceItem) (bool, error) {
			var out struct {
				Markdown string `json:"markdown"`
			}
			if err := a.call(ctx, "NOTION_GET_PAGE_MARKDOWN", map[string]any{"page_id": it.key}, &out); err != nil {
				return false, err
			}
			it.text = out.Markdown
			return strings.TrimSpace(it.text) == "", nil
		}
		items = append(items, it)
	}
	return items, note, nil
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// events are meetings that ended, with what's written in their description. A series often repeats the same
// text each week: it's read once.
func (a *appReader) events(ctx context.Context, since time.Time) ([]*sourceItem, string, error) {
	var out struct {
		Items []struct {
			ID          string `json:"id"`
			Series      string `json:"recurringEventId"`
			Summary     string `json:"summary"`
			Description string `json:"description"`
			Link        string `json:"htmlLink"`
			End         struct {
				At string `json:"dateTime"`
			} `json:"end"`
		} `json:"items"`
		Next string `json:"nextPageToken"`
	}
	if err := a.call(ctx, "GOOGLECALENDAR_EVENTS_LIST", map[string]any{"calendarId": "primary", "timeMin": since.UTC().Format(time.RFC3339),
		"timeMax": time.Now().UTC().Format(time.RFC3339), "singleEvents": true, "maxResults": 250}, &out); err != nil {
		return nil, "", err
	}
	var items []*sourceItem
	for _, e := range out.Items {
		end, err := time.Parse(time.RFC3339, e.End.At)
		text := strings.TrimSpace(htmlTag.ReplaceAllString(e.Description, " "))
		if err != nil || end.After(time.Now()) || text == "" {
			continue
		}
		sum := sha256.Sum256([]byte(text))
		it := &sourceItem{key: "cal:" + cmp.Or(e.Series, e.ID), stamp: hex.EncodeToString(sum[:8]), app: "Google Calendar", title: e.Summary, url: e.Link, when: end.Format("2 Jan 2006"), text: text}
		if slices.ContainsFunc(items, func(x *sourceItem) bool { return x.key == it.key && x.stamp == it.stamp }) {
			continue
		}
		items = append(items, it)
	}
	note := ""
	if out.Next != "" {
		note = "There were a lot of meetings: only the first 250 were read."
	}
	return items, note, nil
}
