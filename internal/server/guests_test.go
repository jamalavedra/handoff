package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/tools"
)

// guestTools is everything a guest may call. A tool added to the registry is closed to guests unless
// it's marked Guest there and listed here: do both only if it reaches nothing but shared tasks.
var guestTools = []string{"comment", "get_task", "react", "register_device", "shared_tasks", "unregister_device", "watch_task"}

// guestFixture is a workspace with one shared and one hidden task, and a browser signed in as each side.
type guestFixture struct {
	*fixture
	acme                    string
	shared, hidden, guestID string
	admin, guest            http.CookieJar
}

func (g *guestFixture) as(jar http.CookieJar) { g.client.Jar = jar }

func (g *guestFixture) tool(name string, in map[string]any) (int, map[string]any) {
	g.t.Helper()
	return g.do("POST", g.acme+"/api/tools/"+name, in, nil)
}

func guestSetup(t *testing.T) *guestFixture {
	g := &guestFixture{fixture: setup(t)}
	g.acme = g.signup("acme")
	g.admin = g.client.Jar
	_, out := g.tool("create_tasks", map[string]any{"tasks": []map[string]any{{"title": "Shared"}, {"title": "Hidden plan"}}})
	id := func(i int) string { return out["tasks"].([]any)[i].(map[string]any)["id"].(string) }
	g.shared, g.hidden = id(0), id(1)
	code, res := g.tool("share_task", map[string]any{"task": g.shared, "email": "gil@out.test"})
	if code != 200 {
		t.Fatalf("share: %d %v", code, res)
	}
	g.guestID = res["guests"].([]any)[0].(map[string]any)["member"].(map[string]any)["id"].(string)
	g.guest, _ = cookiejar.New(nil)
	g.as(g.guest)
	_, out = g.do("POST", g.acme+"/api/login", map[string]string{"email": "gil@out.test", "next": "/tasks/" + g.shared}, nil)
	link, _ := out["dev_link"].(string)
	if code, out := g.do("POST", link, nil, nil); code != 303 || out["_location"] != "/tasks/"+g.shared {
		t.Fatalf("guest sign-in: %d %v", code, out)
	}
	return g
}

func TestGuestToolRegistry(t *testing.T) {
	g := guestSetup(t)
	all := tools.All(g.svc)
	var open []string
	for _, tool := range all {
		if tool.Guest {
			open = append(open, tool.Name)
		}
	}
	slices.Sort(open)
	if !slices.Equal(open, guestTools) {
		t.Fatalf("tools open to guests: %q, expected %q", open, guestTools)
	}
	everyID := map[string]any{"id": g.hidden, "task": g.hidden, "query": "plan", "email": "x@y.test", "body": "x", "comment": "x", "emoji": "👀",
		"tasks": []map[string]any{{"title": "x"}}, "all": true, "turn": "t", "messages": []map[string]any{{"role": "user", "content": "list tasks"}}}
	for _, tool := range all {
		// Inputs are read before the caller is checked, so send only fields of the right shape.
		for _, in := range []map[string]any{{}, everyID} {
			code, out := g.tool(tool.Name, in)
			b, _ := json.Marshal(out)
			if strings.Contains(string(b), "Hidden plan") {
				t.Errorf("%s leaked: %s", tool.Name, b)
			}
			if !tool.Guest && code != 403 && !(code == 400 && strings.Contains(string(b), "invalid input")) {
				t.Errorf("%s: %d %s", tool.Name, code, b)
			}
		}
		if code, _ := g.tool(tool.Name, map[string]any{}); !tool.Guest && code != 403 {
			t.Errorf("%s with no input: %d", tool.Name, code)
		}
	}
	if code, out := g.tool("get_task", map[string]any{"id": g.shared}); code != 200 {
		t.Fatalf("shared task: %d %v", code, out)
	}
	if code, out := g.tool("comment", map[string]any{"id": g.shared, "body": "Looks good"}); code != 200 || len(out["comments"].([]any)) != 1 {
		t.Fatalf("guest comment: %d %v", code, out)
	}
	if code, _ := g.tool("get_task", map[string]any{"id": g.hidden}); code != 404 {
		t.Fatalf("hidden task: %d", code)
	}
}

func TestGuestRoutes(t *testing.T) {
	g := guestSetup(t)
	// Everything else under /api, the OAuth consent that would give a guest an agent, and MCP.
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/oauth/request/x"}, {"POST", "/api/oauth/consent"}, {"GET", "/oauth/mcp/callback?state=x&code=y"},
		{"GET", "/api/agents/x/keys"}, {"POST", "/api/agents/x/keys"}, {"DELETE", "/api/agents/x/keys/y"},
		{"GET", "/api/beads/export"}, {"POST", "/api/beads/import"}, {"POST", "/api/app/code"},
	} {
		if code, out := g.do(r.method, g.acme+r.path, map[string]any{}, nil); code != 403 {
			t.Errorf("%s %s: %d %v", r.method, r.path, code, out)
		}
	}
	if code, _ := g.do("POST", g.acme+"/mcp", map[string]any{}, map[string]string{"Content-Type": "application/json"}); code != 401 {
		t.Errorf("mcp with a guest's session: %d", code)
	}
	if code, _ := g.do("GET", g.acme+"/api/image?u=https://x.test/a.png&s=forged", nil, nil); code == 200 {
		t.Error("unsigned image served")
	}
	code, me := g.do("GET", g.acme+"/api/me", nil, nil)
	if org := me["org"].(map[string]any); code != 200 || me["member"].(map[string]any)["role"] != "guest" || len(org) != 2 {
		t.Errorf("me: %d %v", code, me)
	}

	// An agent the guest came to own (say, a key from when they were a member) is refused everywhere.
	g.as(g.admin)
	_, agent := g.tool("create_agent", map[string]any{"name": "Bot"})
	_, key := g.do("POST", g.acme+"/api/agents/"+agent["id"].(string)+"/keys", nil, nil)
	h := map[string]string{"Authorization": "Bearer " + key["key"].(string), "Content-Type": "application/json"}
	if code, _ := g.do("POST", g.acme+"/api/tools/get_context", map[string]any{}, h); code != 200 {
		t.Fatalf("agent before: %d", code)
	}
	g.sql(`UPDATE members SET owner_id = $1 WHERE id = $2`, g.guestID, agent["id"])
	for _, path := range []string{"/mcp", "/api/tools/get_context", "/api/tools/get_task", "/api/beads/import"} {
		if code, out := g.do("POST", g.acme+path, map[string]any{"id": g.shared}, h); code != 401 {
			t.Errorf("a guest's agent at %s: %d %v", path, code, out)
		}
	}
}

// A guest opens the files their task shows them, and no others.
func TestGuestFiles(t *testing.T) {
	g := guestSetup(t)
	up := func(task, name string) (int, string) {
		code, out := g.do("POST", g.acme+"/api/uploads?name="+name+"&task="+task, "text of "+name, nil)
		id, _ := out["id"].(string)
		return code, id
	}
	g.as(g.admin)
	_, shown := up(g.shared, "shown.txt")
	_, unshown := up(g.shared, "internal.txt")
	_, hidden := up(g.hidden, "hidden.txt")
	for _, c := range []struct{ task, file string }{{g.shared, shown}, {g.hidden, hidden}} {
		if code, out := g.tool("comment", map[string]any{"id": c.task, "body": "See [it](/api/files/" + c.file + ")"}); code != 200 {
			t.Fatalf("comment: %d %v", code, out)
		}
	}
	g.as(g.guest)
	// Naming a file in a message of their own doesn't open it.
	if code, out := g.tool("comment", map[string]any{"id": g.shared, "body": "/api/files/" + unshown}); code != 200 {
		t.Fatalf("guest comment: %d %v", code, out)
	}
	for file, want := range map[string]int{shown: 200, unshown: 404, hidden: 404} {
		if resp, body := g.download(g.acme+"/api/files/"+file, nil); resp.StatusCode != want {
			t.Errorf("file: %d %q, want %d", resp.StatusCode, body, want)
		}
	}
	if code, _ := up(g.shared, "mine.txt"); code != 403 {
		t.Errorf("a guest's upload: %d", code)
	}
}

func TestGuestLiveStreamAndRevoke(t *testing.T) {
	g := guestSetup(t)
	g.endListener()
	req, _ := http.NewRequest("GET", g.acme+"/api/live", nil)
	resp, err := g.client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("live: %v %v", resp, err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if s, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				lines <- s
			}
		}
	}()
	// What a guest hears, up to a message containing want ("" for the stream's end).
	until := func(want string) string {
		t.Helper()
		var got []string
		timeout := time.After(20 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok && want == "" {
					return strings.Join(got, "\n")
				} else if !ok {
					t.Fatalf("stream ended before %q: %q", want, got)
				}
				got = append(got, l)
				if want != "" && strings.Contains(l, want) {
					return strings.Join(got, "\n")
				}
			case <-timeout:
				t.Fatalf("never heard %q: %q", want, got)
			}
		}
	}
	guestClient := g.client.Jar
	g.as(g.admin)
	post := func(name string, in map[string]any) {
		t.Helper()
		if code, out := g.tool(name, in); code != 200 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	// The listener starts with the first viewer: keep talking until the guest hears something.
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
				g.sql(`SELECT pg_notify('handoff_live', json_build_object('org', $1::text, 'kind', 'event', 'task', $2::text)::text)`, g.orgID(), g.shared)
			}
		}
	}()
	until(g.shared)
	close(stop)
	post("comment", map[string]any{"id": g.hidden, "body": "secret"})
	post("watch_task", map[string]any{"id": g.hidden})
	post("create_project", map[string]any{"name": "Secret project"})
	post("update_task", map[string]any{"id": g.shared, "title": "Shared, renamed"})
	before := until(`"event","task":"` + g.shared) // heard while it's still theirs
	post("unshare_task", map[string]any{"task": g.shared, "member": g.guestID})
	// Only that the shared task changed, never who did it or that anything else happened; then one
	// bare "refresh" when it's taken back.
	allowed := []string{`{"kind":"event","task":"` + g.shared + `","actor":""}`, `{"kind":"presence","task":"` + g.shared + `","actor":""}`, `{"kind":"resync","task":"","actor":""}`}
	gone := `{"kind":"event","task":"","actor":""}`
	heard := strings.Fields(before + "\n" + until(""))
	for i, l := range heard {
		if !slices.Contains(allowed, l) && !(l == gone && i == len(heard)-1) {
			t.Errorf("a guest heard %s", l)
		}
	}
	if !slices.Contains(heard, allowed[0]) {
		t.Errorf("a guest didn't hear the shared task change: %q", heard)
	}
	// Taken back: the session is gone, and so is the way back in.
	g.as(guestClient)
	if code, _ := g.tool("get_task", map[string]any{"id": g.shared}); code != 401 {
		t.Errorf("after revoking: %d", code)
	}
	if _, out := g.do("POST", g.acme+"/api/login", map[string]string{"email": "gil@out.test"}, nil); out["dev_link"] != nil {
		t.Error("a revoked guest got a sign-in link")
	}
	_, _ = io.Copy(io.Discard, resp.Body)
}

func (g *guestFixture) orgID() string {
	o, err := g.svc.OrgBySlug(g.t.Context(), "acme")
	if err != nil {
		g.t.Error(err)
		return ""
	}
	return o.ID
}

func (g *guestFixture) sql(q string, args ...any) {
	err := g.svc.DB.InOrg(g.t.Context(), g.orgID(), func(tx pgx.Tx) error {
		_, err := tx.Exec(g.t.Context(), q, args...)
		return err
	})
	if err != nil {
		g.t.Error(err)
	}
}

// endListener drops the server's LISTEN connection when the test ends: it's held for the server's
// life, and closing the test database waits for it.
func (g *guestFixture) endListener() {
	g.t.Cleanup(func() {
		ctx := context.Background()
		var db string
		_ = g.svc.DB.Pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db)
		c, err := pgx.Connect(ctx, os.Getenv("HANDOFF_TEST_DATABASE_URL"))
		if err != nil {
			g.t.Error(err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND query LIKE 'LISTEN%'`, db); err != nil {
			g.t.Error(err)
		}
	})
}
