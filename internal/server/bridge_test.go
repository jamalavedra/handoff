package server_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/auth"
)

const loopbackURI = "http://127.0.0.1:4711/callback"

type pairing struct{ request, client, verifier, challenge string }

func (f *fixture) startPairing(acme, redirect string) (pairing, map[string]any) {
	f.t.Helper()
	code, reg := f.do("POST", acme+"/oauth/register", map[string]any{"client_name": "Handoff bridge on Mac", "redirect_uris": []string{redirect}}, nil)
	if code != 201 {
		f.t.Fatalf("register: %d %v", code, reg)
	}
	p := pairing{client: reg["client_id"].(string), verifier: strings.Repeat("v", 50)}
	sum := sha256.Sum256([]byte(p.verifier))
	p.challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{"client_id": {p.client}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"s"},
		"scope": {"bridge.claude bridge.codex bridge.claude bridge.rm"}, "code_challenge": {p.challenge}, "code_challenge_method": {"S256"}}
	_, out := f.do("GET", acme+"/oauth/authorize?"+q.Encode(), nil, nil)
	p.request = strings.TrimPrefix(out["_location"].(string), "/authorize?request=")
	return p, out
}

func (f *fixture) redeem(acme string, p pairing, redirect string) (int, map[string]any) {
	f.t.Helper()
	u, _ := url.Parse(redirect)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {p.client}, "code": {u.Query().Get("code")}, "redirect_uri": {loopbackURI}, "code_verifier": {p.verifier}}
	return f.do("POST", acme+"/oauth/token", form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

func TestBridgePairing(t *testing.T) {
	f := setup(t)
	acme := f.signup("acme")
	// Only a program on the person's own computer can be paired.
	if _, out := f.startPairing(acme, "https://evil.test/cb"); !strings.Contains(out["_location"].(string), "error=invalid_scope") {
		t.Fatalf("paired a website: %v", out)
	}
	p, _ := f.startPairing(acme, loopbackURI)
	_, info := f.do("GET", acme+"/api/oauth/request/"+p.request, nil, nil)
	b, _ := info["bridge"].(map[string]any)
	if b == nil || b["code"] != auth.PairCode(p.challenge) || b["computer"] != "Mac" || len(b["tools"].([]any)) != 2 {
		t.Fatalf("request: %v", info)
	}
	// Someone else's agent can't be picked, even by name of its id.
	if code, out := f.do("POST", acme+"/api/oauth/consent", map[string]any{"request": p.request, "approve": true,
		"agents": map[string]string{"claude": "00000000-0000-0000-0000-000000000000"}}, nil); code != 403 {
		t.Fatalf("foreign agent: %d %v", code, out)
	}
	code, out := f.do("POST", acme+"/api/oauth/consent", map[string]any{"request": p.request, "approve": true}, nil)
	if code != 200 {
		t.Fatalf("consent: %d %v", code, out)
	}
	back := out["redirect"].(string)
	code, tok := f.redeem(acme, p, back)
	if code != 200 || tok["access_token"] != nil || tok["owner"] != "admin@acme.test" {
		t.Fatalf("token: %d %v", code, tok)
	}
	keys := map[string]string{}
	names := map[string]string{}
	agents := map[string]string{}
	for _, x := range tok["bridge"].([]any) {
		m := x.(map[string]any)
		tool := m["tool"].(string)
		keys[tool], names[tool], agents[tool] = m["key"].(string), m["name"].(string), m["id"].(string)
	}
	if len(keys) != 2 || !strings.HasPrefix(names["claude"], "Claude Code (") {
		t.Fatalf("agents: %v", tok)
	}
	bearer := func(k string) map[string]string { return map[string]string{"Authorization": "Bearer " + k} }

	// The key works for the bridge, and for nothing else while no run is going on.
	if code, out := f.do("GET", acme+"/api/bridge", nil, bearer(keys["claude"])); code != 200 || out["name"] != names["claude"] {
		t.Fatalf("bridge: %d %v", code, out)
	}
	for _, path := range []string{"/mcp", "/api/tools/search_tasks", "/api/tools/wait_for_work"} {
		if code, _ := f.do("POST", acme+path, map[string]any{}, bearer(keys["claude"])); code != 403 {
			t.Fatalf("%s between runs: %d", path, code)
		}
	}
	// An ordinary agent key, and a signed-in person, can't act as the computer.
	_, agent := f.do("POST", acme+"/api/tools/create_agent", map[string]any{"name": "CI bot"}, nil)
	_, key := f.do("POST", acme+"/api/agents/"+agent["id"].(string)+"/keys", nil, nil)
	_, second := f.do("POST", acme+"/api/agents/"+agents["claude"]+"/keys", nil, nil)
	for _, h := range []map[string]string{bearer(key["key"].(string)), bearer(second["key"].(string)), nil} {
		if code, _ := f.do("POST", acme+"/api/bridge/poll", map[string]any{"mode": "full"}, h); code != 401 {
			t.Fatalf("poll as someone else: %d", code)
		}
	}

	// Paired again on the same computer: the same agent is offered, and the old key stops working.
	p2, _ := f.startPairing(acme, loopbackURI)
	f.do("POST", acme+"/api/bridge/poll", map[string]any{"mode": "edit", "computer": "Mac", "leave": true}, bearer(keys["claude"]))
	_, info = f.do("GET", acme+"/api/oauth/request/"+p2.request, nil, nil)
	first := info["bridge"].(map[string]any)["tools"].([]any)[0].(map[string]any)
	if first["tool"] != "claude" || first["agent"] != agents["claude"] {
		t.Fatalf("offered: %v", first)
	}
	if code, out := f.do("POST", acme+"/api/oauth/consent", map[string]any{"request": p2.request, "approve": true,
		"agents": map[string]string{"claude": agents["claude"], "codex": agents["claude"]}}, nil); code != 400 {
		t.Fatalf("one agent for two tools: %d %v", code, out)
	}
	_, out = f.do("POST", acme+"/api/oauth/consent", map[string]any{"request": p2.request, "approve": true, "agents": agents}, nil)
	back2 := out["redirect"].(string)
	code, tok = f.redeem(acme, p2, back2)
	if code != 200 {
		t.Fatalf("again: %d %v", code, tok)
	}
	if code, _ := f.do("GET", acme+"/api/bridge", nil, bearer(keys["claude"])); code != 401 {
		t.Fatalf("old key still works: %d", code)
	}
	fresh := tok["bridge"].([]any)[0].(map[string]any)["key"].(string)
	if code, _ := f.do("GET", acme+"/api/bridge", nil, bearer(fresh)); code != 200 {
		t.Fatalf("new key: %d", code)
	}
	// A replayed code means it leaked: the keys it gave stop working.
	if code, _ := f.redeem(acme, p2, back2); code != 400 {
		t.Fatalf("replayed: %d", code)
	}
	if code, _ := f.do("GET", acme+"/api/bridge", nil, bearer(fresh)); code != 401 {
		t.Fatalf("key survives a replayed code: %d", code)
	}
}

// Work reaches a waiting agent, and a waiting computer, within a second of being given.
func TestWaitingHearsWithinASecond(t *testing.T) {
	f := setup(t)
	f.endListener()
	acme := f.signup("acme")
	_, agent := f.do("POST", acme+"/api/tools/create_agent", map[string]any{"name": "Bot"}, nil)
	_, key := f.do("POST", acme+"/api/agents/"+agent["id"].(string)+"/keys", nil, nil)
	p, _ := f.startPairing(acme, loopbackURI)
	_, out := f.do("POST", acme+"/api/oauth/consent", map[string]any{"request": p.request, "approve": true}, nil)
	_, tok := f.redeem(acme, p, out["redirect"].(string))
	cc := tok["bridge"].([]any)[0].(map[string]any)

	hears := func(assignee, path, bearer string, body map[string]any, got func(map[string]any) bool) {
		t.Helper()
		// The waiting call goes without the person's cookie, as an agent's does.
		client := *f.client
		client.Jar, _ = cookiejar.New(nil)
		wf := &fixture{t: t, svc: f.svc, client: &client}
		type answer struct {
			at  time.Time
			out map[string]any
		}
		done := make(chan answer, 1)
		go func() {
			_, out := wf.do("POST", acme+path, body, map[string]string{"Authorization": "Bearer " + bearer})
			done <- answer{time.Now(), out}
		}()
		time.Sleep(700 * time.Millisecond) // let the call open and the server listen
		given := time.Now()
		if code, out := f.do("POST", acme+"/api/tools/create_tasks", map[string]any{"tasks": []map[string]any{{"title": "for " + assignee, "assignee": assignee}}}, nil); code != 200 {
			t.Fatalf("create: %v", out)
		}
		a := <-done
		if !got(a.out) || a.at.Sub(given) > time.Second {
			t.Fatalf("%s heard after %s: %v", assignee, a.at.Sub(given), a.out)
		}
	}
	hears("Bot", "/api/tools/wait_for_work", key["key"].(string), map[string]any{"seconds": 10}, func(o map[string]any) bool {
		w, _ := o["work"].([]any)
		return len(w) == 1 && w[0].(map[string]any)["task_title"] == "for Bot"
	})
	hears(cc["name"].(string), "/api/bridge/poll", cc["key"].(string), map[string]any{"mode": "edit"}, func(o map[string]any) bool { return o["run"] != nil })
}
