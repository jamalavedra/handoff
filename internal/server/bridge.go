package server

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/joalavedra/handoff/internal/auth"
	"github.com/joalavedra/handoff/internal/core"
)

// The routes `handoff bridge` calls from a person's own computer (see core/bridge.go). They take only the
// key that computer was paired with, and aren't tools: the coding tool it starts never sees them.

// bridgeTools are the tools a sign-in asks to pair a computer for ("bridge.claude bridge.codex"); nil
// for any other client.
func bridgeTools(scope string) []string {
	var out []string
	for _, s := range strings.Fields(scope) {
		if t, ok := strings.CutPrefix(s, "bridge."); ok && core.BridgeTools[t] != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// bridgeComputer is the computer's name, from the name its bridge registered with.
func bridgeComputer(c *auth.Client) string {
	return strings.TrimPrefix(c.Name, "Handoff bridge on ")
}

func loopback(redirect string) bool {
	u, err := url.Parse(redirect)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1"
}

// keyPrincipal is the member an API key belongs to.
func (s *Server) keyPrincipal(r *http.Request, via string) (*core.Principal, error) {
	org := orgFrom(r)
	id, err := s.Auth.APIKeyMember(r.Context(), org.ID, bearer(r))
	if err != nil {
		return nil, err
	}
	return s.Svc.Principal(r.Context(), org, id, via)
}

func (s *Server) bridgePrincipal(w http.ResponseWriter, r *http.Request) *core.Principal {
	p, err := s.keyPrincipal(r, "bridge")
	ok := false
	if err == nil {
		ok, err = s.Svc.IsBridgeKey(r.Context(), p, bearer(r))
	}
	if err != nil || !ok {
		writeErr(w, 401, "this computer isn't connected to the workspace any more; pair it again")
		return nil
	}
	return p
}

func (s *Server) bridgeStatus(w http.ResponseWriter, r *http.Request) {
	if p := s.bridgePrincipal(w, r); p != nil {
		writeJSON(w, 200, map[string]string{"name": p.Member.Name, "workspace": p.Org.Name})
	}
}

// bridgeCall answers a bridge route: the body in, whatever fn returns out.
func bridgeCall[In, Out any](s *Server, w http.ResponseWriter, r *http.Request, fn func(*core.Principal, In) (Out, error)) {
	p := s.bridgePrincipal(w, r)
	if p == nil {
		return
	}
	var in In
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "bad request")
		return
	}
	out, err := fn(p, in)
	if r.Context().Err() != nil {
		return // the bridge hung up: it calls again when it's back
	}
	if err != nil {
		writeCoreErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) bridgePoll(w http.ResponseWriter, r *http.Request) {
	bridgeCall(s, w, r, func(p *core.Principal, in core.BridgePollIn) (core.BridgePollOut, error) {
		return s.Svc.BridgePoll(r.Context(), p, in)
	})
}

func (s *Server) bridgeStart(w http.ResponseWriter, r *http.Request) {
	bridgeCall(s, w, r, func(p *core.Principal, _ struct{}) (core.BridgeWork, error) {
		return s.Svc.BridgeStart(r.Context(), p, r.PathValue("id"))
	})
}

func (s *Server) bridgeStep(w http.ResponseWriter, r *http.Request) {
	bridgeCall(s, w, r, func(p *core.Principal, in core.ActivityStep) (struct{}, error) {
		return struct{}{}, s.Svc.BridgeStep(r.Context(), p, r.PathValue("id"), in)
	})
}

func (s *Server) bridgeFinish(w http.ResponseWriter, r *http.Request) {
	bridgeCall(s, w, r, func(p *core.Principal, in core.BridgeResult) (struct{}, error) {
		return struct{}{}, s.Svc.BridgeFinish(r.Context(), p, r.PathValue("id"), in)
	})
}
