package server_test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

func (f *fixture) download(u string, hdr map[string]string) (*http.Response, string) {
	f.t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestFilesOverHTTP(t *testing.T) {
	f := setup(t)
	globex := f.signup("globex")
	acme := f.signup("acme")
	_, out := f.do("POST", acme+"/api/tools/create_tasks", map[string]any{"tasks": []map[string]any{{"title": "Files"}}}, nil)
	task := out["tasks"].([]any)[0].(map[string]any)["id"].(string)
	up := func(name, data string) (int, map[string]any) {
		return f.do("POST", acme+"/api/uploads?task="+task+"&name="+url.QueryEscape(name), data, nil)
	}
	must := func(name, data string) string {
		t.Helper()
		code, out := up(name, data)
		if code != 201 {
			t.Fatalf("upload %s: %d %v", name, code, out)
		}
		return acme + "/api/files/" + out["id"].(string)
	}

	const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	const evil = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(document.cookie)</script></svg>`
	shot := must("shot.png", png)
	for _, c := range []struct{ u, data, kind, disposition string }{
		{shot, png, "image/png", `inline; filename=shot.png`},
		// Anything that could run as a page on the workspace's address downloads instead.
		{must("logo.svg", evil), evil, "text/plain", `attachment; filename=logo.svg`},
		{must("page.html", "<!doctype html>"+evil), "<!doctype html>" + evil, "text/plain", `attachment; filename=page.html`},
		{must("fake.png", evil), evil, "text/plain", `attachment; filename=fake.png`},
		{must("c.pdf", "%PDF-1.7"), "%PDF-1.7", "application/pdf", `attachment; filename=c.pdf`},
		{must("a\"\r\nSet-Cookie: x=1;é.txt", "hi"), "hi", "text/plain", `attachment; filename*=utf-8''a%22Set-Cookie%3A%20x%3D1%3B%C3%A9.txt`},
	} {
		resp, body := f.download(c.u, nil)
		h := resp.Header
		if resp.StatusCode != 200 || body != c.data || h.Get("Content-Type") != c.kind || h.Get("Content-Disposition") != c.disposition {
			t.Errorf("%s: %d %v", c.disposition, resp.StatusCode, h)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
			h.Get("Cross-Origin-Resource-Policy") != "same-origin" || !strings.HasPrefix(h.Get("Cache-Control"), "private") || h.Get("Set-Cookie") != "" {
			t.Errorf("%s: headers %v", c.disposition, h)
		}
	}
	// Unchanged: no second download.
	resp, _ := f.download(shot, nil)
	if resp, body := f.download(shot, map[string]string{"If-None-Match": resp.Header.Get("ETag")}); resp.StatusCode != 304 || body != "" {
		t.Fatalf("revalidation: %d", resp.StatusCode)
	}

	// Refused: too big, unknown kinds, no parent, no CSRF header.
	if code, out := up("big.txt", strings.Repeat("a", core.MaxFileBytes+1)); code != 413 || !strings.Contains(out["error"].(string), "10 MB") {
		t.Fatalf("over-size: %d %v", code, out)
	}
	if code, _ := up("setup.exe", "MZ\x90\x00"); code != 400 {
		t.Fatalf("exe: %d", code)
	}
	if code, _ := f.do("POST", acme+"/api/uploads?name=x.txt", "x", nil); code != 400 {
		t.Fatalf("no parent: %d", code)
	}
	if code, _ := f.do("POST", acme+"/api/uploads?task="+task+"&name=x.txt", "x", map[string]string{"X-Handoff": ""}); code != 403 {
		t.Fatalf("no X-Handoff: %d", code)
	}

	// An agent with a key attaches and downloads; one that can't see the project gets 404.
	key := func(name string, projects []string) map[string]string {
		_, a := f.do("POST", acme+"/api/tools/create_agent", map[string]any{"name": name, "permissions": map[string]any{
			"projects": projects, "actions": []string{"read", "update"}, "approval": []string{}}}, nil)
		_, k := f.do("POST", acme+"/api/agents/"+a["id"].(string)+"/keys", nil, nil)
		return map[string]string{"Authorization": "Bearer " + k["key"].(string)}
	}
	bot, outsider := key("Bot", []string{"*"}), key("Outsider", []string{})
	if code, out := f.do("POST", acme+"/api/uploads?task="+task+"&name=r.csv", "a,b", bot); code != 201 || out["created_by"].(map[string]any)["name"] != "Bot" {
		t.Fatalf("agent upload: %d %v", code, out)
	}
	if resp, body := f.download(shot, bot); resp.StatusCode != 200 || body != png {
		t.Fatalf("agent download: %d", resp.StatusCode)
	}
	if resp, body := f.download(shot, outsider); resp.StatusCode != 404 || strings.Contains(body, task) {
		t.Fatalf("outsider: %d %s", resp.StatusCode, body)
	}
	if code, _ := f.do("POST", acme+"/api/uploads?task="+task+"&name=x.txt", "x", outsider); code != 404 {
		t.Fatalf("outsider upload: %d", code)
	}
	// Another workspace doesn't have it, and signed out nobody does.
	if resp, _ := f.download(strings.Replace(shot, acme, globex, 1), nil); resp.StatusCode != 404 {
		t.Fatalf("other workspace: %d", resp.StatusCode)
	}
	if code, _ := f.do("POST", acme+"/api/tools/trash_task", map[string]any{"id": task}, nil); code != 200 {
		t.Fatalf("trash: %d", code)
	}
	if resp, _ := f.download(shot, nil); resp.StatusCode != 404 {
		t.Fatalf("after trashing the task: %d", resp.StatusCode)
	}
	f.client.Jar, _ = cookiejar.New(nil)
	if resp, _ := f.download(shot, nil); resp.StatusCode != 401 {
		t.Fatalf("signed out: %d", resp.StatusCode)
	}
}

func TestImportOverHTTP(t *testing.T) {
	f := setup(t)
	acme := f.signup("acme")
	file := "Title,Section\nCall Ana,Now\n"
	code, out := f.do("POST", acme+"/api/import?name=List.csv", file, nil)
	if code != 200 || out["applied"] != false || out["new"] != 1.0 || out["project_id"] != nil {
		t.Fatalf("preview: %d %v", code, out)
	}
	if code, out = f.do("POST", acme+"/api/import?name=List.csv&apply=1", file, nil); code != 200 || out["project_id"] == nil {
		t.Fatalf("apply: %d %v", code, out)
	}
	if code, out = f.do("POST", acme+"/api/import?name=x", "a,b\n1,2", nil); code != 400 {
		t.Fatalf("no title column: %d %v", code, out)
	}
	if code, _ = f.do("POST", acme+"/api/import?name=x", strings.Repeat("x", 10<<20+1), nil); code != 413 {
		t.Fatalf("too large: %d", code)
	}
	if code, _ = f.do("POST", acme+"/api/import?name=x", file, map[string]string{"X-Handoff": "0"}); code != 403 {
		t.Fatalf("without the header: %d", code)
	}
}
