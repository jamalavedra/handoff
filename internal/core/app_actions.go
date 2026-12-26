package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// App actions: when the agent calls one of an app's actions (send an email, post on X, create an
// event), nothing runs. The call is saved with its exact arguments and shown under the agent's message
// as a card with everything that would go out; it runs only when the person whose account it is taps
// Send, and runs exactly what the card showed, with the words as they left them. The model never runs one,
// and nobody else can approve or edit.
// Others who see the task see that an action waits, never what's in it: an email or a DM is private.

// maxActionsPerTurn bounds how many actions one message can prepare.
const maxActionsPerTurn = 3

type ActionField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	// Words marks the text the person may rewrite before approving; the rest (who, where) stays as prepared.
	Words bool `json:"words,omitempty"`
}

// wordArgs are the arguments that hold an action's words, in every action of the catalog.
var wordArgs = []string{"subject", "body", "message_body", "markdown_text", "text", "title", "markdown", "summary", "description", "location"}

const maxWords = 50000

// ActionOut is an action as its card shows it.
type ActionOut struct {
	ID     string        `json:"id"`
	App    string        `json:"app"`
	Title  string        `json:"title"`
	Verb   string        `json:"verb"` // what its approve button says: Send, Post, Save draft…
	Fields []ActionField `json:"fields"`
	Status string        `json:"status"`
	Result string        `json:"result,omitempty"`
	Mine   bool          `json:"mine"` // whether the viewer is the one who can approve it
}

// actionStuck is how long a send may go unanswered before its card says so. It's never run again
// by itself: it may have gone out.
const actionStuck = 10 * time.Minute

type ActionIDIn struct {
	ID string `json:"id" jsonschema:"the action's id"`
}

type DecideActionIn struct {
	ID      string `json:"id" jsonschema:"the action's id"`
	Approve bool   `json:"approve" jsonschema:"true runs it now; false cancels it"`
	// Edits come with the approval, so what runs is what that person had in front of them.
	Edits map[string]string `json:"edits,omitempty" jsonschema:"with approve: new text for the action's words, by field key"`
}

// actionTitles name the catalog's actions on their cards, and their approve buttons.
var actionTitles = map[string][2]string{
	"GMAIL_SEND_EMAIL":                     {"Send an email", "Send"},
	"GMAIL_REPLY_TO_THREAD":                {"Reply to an email", "Send"},
	"GMAIL_CREATE_EMAIL_DRAFT":             {"Save an email draft", "Save draft"},
	"GOOGLECALENDAR_CREATE_EVENT":          {"Create a calendar event", "Create"},
	"SLACK_SEND_MESSAGE":                   {"Send a Slack message", "Send"},
	"NOTION_CREATE_NOTION_PAGE":            {"Create a Notion page", "Create"},
	"LINEAR_CREATE_LINEAR_ISSUE":           {"Create a Linear issue", "Create"},
	"LINEAR_CREATE_LINEAR_COMMENT":         {"Comment on a Linear issue", "Comment"},
	"TWITTER_CREATION_OF_A_POST":           {"Post on X", "Post"},
	"TWITTER_SEND_A_NEW_MESSAGE_TO_A_USER": {"Send a direct message on X", "Send"},
}

// actionFields lists every argument, so the card hides nothing that would be sent: text as is,
// anything else as JSON.
func actionFields(args map[string]any) []ActionField {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []ActionField{}
	for _, k := range keys {
		var v string
		switch x := args[k].(type) {
		case nil:
			continue
		case string:
			v = x
		default:
			b, _ := json.Marshal(x)
			v = string(b)
		}
		if strings.TrimSpace(v) == "" {
			continue
		}
		out = append(out, ActionField{Key: k, Label: strings.ReplaceAll(k, "_", " "), Value: v, Words: isWords(k, args[k])})
	}
	return out
}

func isWords(key string, v any) bool {
	_, text := v.(string)
	return text && slices.Contains(wordArgs, key)
}

// edit rewrites the action's words. Only text the card showed can change, and it can't be emptied.
func (r *actionRow) edit(edits map[string]string) error {
	for k, v := range edits {
		if old, ok := r.args[k]; !ok || !isWords(k, old) {
			return errf(ErrInvalid, "%q can't be edited", k)
		}
		if strings.TrimSpace(v) == "" {
			return errf(ErrInvalid, "%s can't be empty", strings.ReplaceAll(k, "_", " "))
		}
		if len(v) > maxWords {
			return errf(ErrTooLarge, "%s is too long", strings.ReplaceAll(k, "_", " "))
		}
		r.args[k] = v
	}
	return nil
}

func actionOut(id, tool string, args map[string]any, status, result string, mine bool) ActionOut {
	if !mine {
		args = nil
	}
	t := actionTitles[tool]
	if t[0] == "" {
		t = [2]string{strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(tool, strings.ToUpper(appOfTool(tool))+"_"), "_", " ")), "Approve"}
	}
	return ActionOut{ID: id, App: appName(appOfTool(tool)), Title: t[0], Verb: t[1], Fields: actionFields(args), Status: status, Result: result, Mine: mine}
}

// proposeAction saves an action the model asked for and puts its card under the message.
func (a *assistantRun) proposeAction(ctx context.Context, t extTool, args string) string {
	step := AssistantStep{Type: "tool", Tool: t.fn}
	var in map[string]any
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil || in == nil {
		step.Summary, step.Error = "Couldn't prepare "+t.conn+" action", "arguments aren't a JSON object"
		a.add(ctx, step)
		return `{"error":"give the arguments as a JSON object"}`
	}
	// The same action prepared again in this turn (a retry) keeps its first card.
	norm, _ := json.Marshal(in)
	key := "action " + t.tool + " " + string(norm)
	if prev, ok := a.turn.done[key]; ok {
		return prev
	}
	n := 0
	for _, b := range a.out.Blocks {
		if b.Type == "action" {
			n++
		}
	}
	if n >= maxActionsPerTurn {
		step.Summary, step.Error = "Didn't prepare another action", "too many in one message"
		a.add(ctx, step)
		return fmt.Sprintf(`{"error":"at most %d actions per message"}`, maxActionsPerTurn)
	}
	var id string
	err := a.s.DB.InOrg(ctx, a.p.Org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO app_actions (org_id, member_id, task_id, tool, args) VALUES ($1, $2, nullif($3, ''), $4, $5) RETURNING id::text`,
			a.p.Org.ID, a.p.Member.ID, a.task, t.tool, norm).Scan(&id)
	})
	if err != nil {
		step.Summary, step.Error = "Couldn't prepare "+t.conn+" action", "internal error"
		a.add(ctx, step)
		return `{"error":"couldn't save the action"}`
	}
	// The message keeps only what the card is; its contents are fetched by their owner (GetAppAction).
	card := actionOut(id, t.tool, nil, "pending", "", false)
	d, _ := json.Marshal(card)
	a.out.Blocks = append(a.out.Blocks, Block{Type: "action", Data: d})
	step.Summary = "Prepared: " + card.Title + " (" + card.App + ")"
	a.add(ctx, step)
	res := `{"ok":true,"status":"waiting for the person to tap Send on the card under your message; it has NOT been sent. Say in one line that it's ready for their tap."}`
	if a.turn.done == nil {
		a.turn.done = map[string]string{}
	}
	// Saved with the turn at once, card and all, so a retried turn shows this card instead of preparing another.
	a.turn.done[key] = res
	a.turn.blocks = slices.Clone(a.out.Blocks)
	a.s.saveTurn(ctx, a.turn, true)
	return res
}

type actionRow struct {
	id, member, task, tool, status, result string
	args                                   map[string]any
	decided                                *time.Time
}

func scanAction(row pgx.Row) (actionRow, error) {
	var r actionRow
	var raw []byte
	err := row.Scan(&r.id, &r.member, &r.task, &r.tool, &raw, &r.status, &r.result, &r.decided)
	if err == nil {
		err = json.Unmarshal(raw, &r.args)
	}
	return r, err
}

const actionCols = `id::text, member_id::text, coalesce(task_id, ''), tool, args, status, result, decided_at`

// shown is how the card reads: a send that never came back (the server stopped mid-way) says so.
func (r actionRow) shown(mine bool) ActionOut {
	if r.status == "sending" && r.decided != nil && time.Since(*r.decided) > actionStuck {
		r.status, r.result = "failed", "No answer from "+appName(appOfTool(r.tool))+": check there whether it went out before doing it again."
	}
	return actionOut(r.id, r.tool, r.args, r.status, r.result, mine)
}

// GetAppAction is an action's card as it stands. Its owner sees it, and so does anyone who can see
// the task it was prepared on.
func (s *Service) GetAppAction(ctx context.Context, p *Principal, in ActionIDIn) (ActionOut, error) {
	if p.IsGuest() {
		return ActionOut{}, ErrGuest // it's someone's own account, even on a task shared with the guest
	}
	var r actionRow
	err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		var err error
		r, err = scanAction(tx.QueryRow(ctx, `SELECT `+actionCols+` FROM app_actions WHERE id::text = $1`, in.ID))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ActionOut{}, errf(ErrNotFound, "no such action")
	}
	if err != nil {
		return ActionOut{}, err
	}
	if r.member != p.Member.ID {
		if r.task == "" {
			return ActionOut{}, errf(ErrNotFound, "no such action")
		}
		if _, err := s.GetTask(ctx, p, TaskIDIn{ID: r.task}); err != nil {
			return ActionOut{}, errf(ErrNotFound, "no such action")
		}
	}
	return r.shown(r.member == p.Member.ID), nil
}

// DecideAppAction runs or cancels an action. Only the person whose account it uses can, from the app.
func (s *Service) DecideAppAction(ctx context.Context, p *Principal, in DecideActionIn) (ActionOut, error) {
	if err := p.requirePerson(); err != nil {
		return ActionOut{}, err
	}
	if err := s.requireApps(); err != nil {
		return ActionOut{}, err
	}
	next := "cancelled"
	if in.Approve {
		next = "sending"
	}
	// Claim it first, so a double tap or a second tab can't run it twice.
	var r actionRow
	err := s.DB.InOrg(ctx, p.Org.ID, func(tx pgx.Tx) error {
		var err error
		r, err = scanAction(tx.QueryRow(ctx, `SELECT `+actionCols+` FROM app_actions WHERE id::text = $1 AND member_id = $2 FOR UPDATE`, in.ID, p.Member.ID))
		if err != nil {
			return err
		}
		if r.status != "pending" {
			return errf(ErrConflict, "this action is already %s", r.status)
		}
		if in.Approve {
			if err := r.edit(in.Edits); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE app_actions SET status = $2, args = $3, decided_at = now() WHERE id::text = $1`, in.ID, next, r.args)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ActionOut{}, errf(ErrNotFound, "no such action")
	}
	if err != nil {
		return ActionOut{}, err
	}
	r.status = next
	if in.Approve {
		// Once claimed it runs to the end and its outcome is kept, even if the person leaves the page.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		r.status, r.result = s.runAppAction(rctx, p, r)
		err := s.DB.InOrg(rctx, p.Org.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(rctx, `UPDATE app_actions SET status = $2, result = $3 WHERE id::text = $1`, r.id, r.status, r.result)
			return err
		})
		if err != nil {
			return ActionOut{}, err
		}
	}
	return actionOut(r.id, r.tool, r.args, r.status, r.result, true), nil
}

// runAppAction runs the saved action through the person's own session, as saved, and says how it went.
// The session is checked first (made again if Composio forgot it), and the app must still be connected.
func (s *Service) runAppAction(ctx context.Context, p *Principal, r actionRow) (status, result string) {
	app := appOfTool(r.tool)
	if !isAction(r.tool) || !slices.ContainsFunc(s.catalog(), func(c catalogApp) bool { return c.Slug == app }) {
		return "failed", "this action isn't offered any more"
	}
	a, items, err := s.sessionToolkits(ctx, p)
	if err != nil {
		return "failed", clip(err.Error(), 300)
	}
	if !slices.ContainsFunc(items, func(t composioToolkit) bool { return t.Slug == app && t.active() }) {
		return "failed", appName(app) + " isn't connected: connect it in Settings → Apps, then ask again"
	}
	args, _ := json.Marshal(r.args)
	sessions := extSessions{}
	defer sessions.close()
	t := extTool{conn: appName(app), tool: r.tool, server: s.appServer(p.Member.ID, a.mcpURL), action: true}
	text, err := s.callExternal(ctx, sessions, t, args)
	if err != nil {
		return "failed", clip(noURL(err), 300)
	}
	// Composio answers with its own success flag inside the tool's text.
	var res struct {
		Successful *bool  `json:"successful"`
		Error      string `json:"error"`
	}
	if json.Unmarshal([]byte(text), &res) == nil && res.Successful != nil && !*res.Successful {
		return "failed", clip(cmp.Or(res.Error, "the app refused it"), 300)
	}
	return "sent", ""
}
