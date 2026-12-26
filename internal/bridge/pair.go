package bridge

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/joalavedra/handoff/internal/auth"
)

func computerName() string {
	h, _ := os.Hostname()
	h = strings.TrimSuffix(h, ".local")
	if h == "" {
		return "this computer"
	}
	return h
}

func openBrowser(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Run()
}

// pair joins the tools on this computer to a workspace: the person approves in their browser, comparing a
// code, and each tool becomes an agent of theirs with a key of its own. It's the sign-in every MCP client
// uses (OAuth with PKCE), asking for the tools' agents.
func (b *bridge) pair(ctx context.Context, out io.Writer, address, folder string, open func(string) error) error {
	base, err := workspaceURL(address)
	if err != nil {
		return err
	}
	if folder, err = b.checkFolder(folder); err != nil {
		return err
	}
	var found, scope []string
	for name := range tools {
		if _, err := exec.LookPath(name); err == nil {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return errors.New("neither claude nor codex is installed on this computer")
	}
	slices.Sort(found)
	for _, t := range found {
		scope = append(scope, "bridge."+t)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	redirect := "http://" + l.Addr().String() + "/callback"
	var reg struct {
		ClientID string `json:"client_id"`
	}
	body, _ := json.Marshal(map[string]any{"client_name": "Handoff bridge on " + b.computer, "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none"})
	if err := post(ctx, base+"/oauth/register", "application/json", body, &reg); err != nil {
		l.Close()
		return fmt.Errorf("%s: %w", base, err)
	}
	verifier, state := auth.NewToken(""), auth.NewToken("")
	challenge := auth.Challenge(verifier)
	q := url.Values{"client_id": {reg.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {state},
		"scope": {strings.Join(scope, " ")}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	page := base + "/oauth/authorize?" + q.Encode()

	type answer struct{ code, err string }
	got := make(chan answer, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		if r.URL.Path != "/callback" || subtle.ConstantTimeCompare([]byte(v.Get("state")), []byte(state)) != 1 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if v.Get("code") != "" {
			fmt.Fprintln(w, "Approved. You can close this page and go back to the terminal.")
		} else {
			fmt.Fprintln(w, "Nothing was connected. You can close this page.")
		}
		select {
		case got <- answer{v.Get("code"), v.Get("error")}:
		default:
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()

	fmt.Fprintf(out, "Approve this computer in your browser. The page must show this code:\n\n    %s\n\nIf the browser doesn't open, go to:\n%s\n\n", auth.PairCode(challenge), page)
	_ = open(page) // the address is on screen either way
	ctx, cancel := context.WithTimeout(ctx, auth.OAuthRequestTTL)
	defer cancel()
	var a answer
	select {
	case a = <-got:
	case <-ctx.Done():
		return errors.New("nobody approved it in time; run the command again")
	}
	if a.code == "" {
		return errors.New("it wasn't approved, so nothing was connected")
	}
	var tok struct {
		Owner  string           `json:"owner"`
		Bridge []auth.BridgeKey `json:"bridge"`
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {reg.ClientID}, "code": {a.code}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	if err := post(ctx, base+"/oauth/token", "application/x-www-form-urlencoded", []byte(form.Encode()), &tok); err != nil {
		return err
	}
	c, err := b.config()
	if err != nil {
		return err
	}
	slices.SortFunc(tok.Bridge, func(x, y auth.BridgeKey) int { return strings.Compare(x.Tool, y.Tool) })
	for _, k := range tok.Bridge {
		// Pairing again starts from the safe settings; a choice like full access is made again on purpose.
		c.Agents = slices.DeleteFunc(c.Agents, func(x *Agent) bool { return x.ID == k.ID || x.URL == base && x.Tool == k.Tool })
		c.Agents = append(c.Agents, &Agent{Tool: k.Tool, URL: base, ID: k.ID, Name: k.Name, Key: k.Key, Owner: tok.Owner,
			Folder: folder, Mode: modeEdit, LimitMinutes: defaultLimit, Allowed: []string{}})
		fmt.Fprintf(out, "Connected %s as @%s, working in %s.\n", tools[k.Tool].name, k.Name, folder)
	}
	return b.save(c)
}

func post(ctx context.Context, u, contentType string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	return send(req, out)
}
