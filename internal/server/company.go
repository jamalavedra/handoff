package server

import (
	"log/slog"
	"net/http"
	"net/url"

	"github.com/joalavedra/handoff/internal/core"
)

// The company's own sign-in (core/oidc.go). companyCookie carries one sign-in through the provider and back.
const companyCookie = "handoff_company"

func (s *Server) companyStart(w http.ResponseWriter, r *http.Request) {
	org := orgFrom(r)
	// The provider sends people back to the workspace's own address, where the cookie has to be.
	if home, err := url.Parse(s.Svc.OrgURL(org)); err == nil && home.Host != r.Host {
		http.Redirect(w, r, home.String()+"/auth/company?"+url.Values{"next": {safeNext(r.URL.Query().Get("next"))}}.Encode(), http.StatusFound)
		return
	}
	// No limit per address, unlike email links: a whole office signs in from one, and it sends nothing.
	to, flow, err := s.Svc.StartCompanySignIn(r.Context(), org, safeNext(r.URL.Query().Get("next")))
	if err != nil {
		slog.Warn("company sign-in: start", "org", org.Slug, "err", err)
		http.Redirect(w, r, "/login?error=company", http.StatusSeeOther)
		return
	}
	s.setCompanyCookie(w, flow, 600)
	http.Redirect(w, r, to, http.StatusFound)
}

func (s *Server) setCompanyCookie(w http.ResponseWriter, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: companyCookie, Value: v, Path: "/auth/company", HttpOnly: true, Secure: s.Cfg.Secure(), SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (s *Server) companyCallback(w http.ResponseWriter, r *http.Request) {
	org := orgFrom(r)
	flow := ""
	if c, err := r.Cookie(companyCookie); err == nil {
		flow = c.Value
	}
	s.setCompanyCookie(w, "", -1)
	q := r.URL.Query()
	m, next, err := s.Svc.FinishCompanySignIn(r.Context(), org, flow, q.Get("state"), q.Get("code"))
	if err != nil {
		slog.Warn("company sign-in", "org", org.Slug, "provider_error", q.Get("error"), "err", err)
		http.Redirect(w, r, "/login?error="+loginError(err, "company"), http.StatusSeeOther)
		return
	}
	s.signIn(w, r, m, true, next)
}

// loginError is what the sign-in page says about err.
func loginError(err error, other string) string {
	switch {
	case core.IsCode(err, core.ErrAsked):
		return "asked"
	case core.IsCode(err, core.ErrForbidden):
		return "denied"
	}
	return other
}
