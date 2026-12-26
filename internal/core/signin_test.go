package core_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/core"
)

// dns answers TXT lookups from a map.
func (e *env) dns(records map[string][]string) {
	e.s.LookupTXT = func(_ context.Context, name string) ([]string, error) {
		if r, ok := records[name]; ok {
			return r, nil
		}
		return nil, errors.New("no such host")
	}
}

// domain adds a domain to p's workspace and proves it.
func (e *env) domain(t *testing.T, p *core.Principal, domain, joining string) {
	t.Helper()
	out, err := e.s.SetDomain(e.ctx, p, core.SetDomainIn{Domain: domain, Joining: joining})
	if err != nil {
		t.Fatal(err)
	}
	d := out.Domains[len(out.Domains)-1]
	e.dns(map[string][]string{d.RecordName: {"v=spf1 -all", d.RecordValue}})
	if out, err = e.s.VerifyDomain(e.ctx, p, core.DomainIn{Domain: domain}); err != nil || !out.Domains[len(out.Domains)-1].Verified {
		t.Fatal(out, err)
	}
}

func TestDomainNeedsProof(t *testing.T) {
	e := setup(t)
	joan, globex := e.org(t, "acme"), e.org(t, "globex")
	ana := e.person(t, joan, "Ana")
	refused := func(p *core.Principal, email string) {
		t.Helper()
		if err := e.s.CanSignIn(e.ctx, p.Org, email); !core.IsCode(err, core.ErrForbidden) {
			t.Errorf("%s may sign in: %v", email, err)
		}
		if _, err := e.s.MemberForLogin(e.ctx, p.Org, email, ""); !core.IsCode(err, core.ErrForbidden) {
			t.Errorf("%s joined: %v", email, err)
		}
	}
	out, err := e.s.SetDomain(e.ctx, joan, core.SetDomainIn{Domain: " @Acme.com "})
	if err != nil || len(out.Domains) != 1 || out.Domains[0].Domain != "acme.com" || out.Domains[0].Verified {
		t.Fatalf("%+v %v", out, err)
	}
	rec := out.Domains[0]
	refused(joan, "new@acme.com")
	for _, r := range []map[string][]string{{}, {rec.RecordName: {"handoff-verification=wrong"}}, {"acme.com": {rec.RecordValue}}} {
		e.dns(r)
		if _, err := e.s.VerifyDomain(e.ctx, joan, core.DomainIn{Domain: "acme.com"}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("verified with %v: %v", r, err)
		}
	}
	refused(joan, "new@acme.com")
	// Another workspace can't use this one's record.
	if _, err := e.s.SetDomain(e.ctx, globex, core.SetDomainIn{Domain: "acme.com"}); err != nil {
		t.Fatal(err)
	}
	e.dns(map[string][]string{rec.RecordName: {rec.RecordValue}})
	if _, err := e.s.VerifyDomain(e.ctx, globex, core.DomainIn{Domain: "acme.com"}); !core.IsCode(err, core.ErrInvalid) {
		t.Errorf("globex verified with acme's record: %v", err)
	}
	if _, err := e.s.VerifyDomain(e.ctx, joan, core.DomainIn{Domain: "acme.com"}); err != nil {
		t.Fatal(err)
	}
	e.domain(t, joan, "acme.io", "closed")
	if m, err := e.s.MemberForLogin(e.ctx, joan.Org, "new@acme.com", "New"); err != nil || m.Role != "member" || m.Status != "active" {
		t.Errorf("joining: %+v %v", m, err)
	}
	refused(joan, "new@acme.io")
	refused(joan, "new@sub.acme.com")
	refused(joan, "x@evil@acme.com")
	refused(globex, "new@acme.com")
	for _, bad := range []string{"", "acme", "a b.com", "https://acme.com", "acme.com/x", "-a.com", "localhost", "1.2.3.4"} {
		if _, err := e.s.SetDomain(e.ctx, joan, core.SetDomainIn{Domain: bad}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := e.s.SetDomain(e.ctx, ana, core.SetDomainIn{Domain: "ana.com"}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("a member set a domain: %v", err)
	}
	for _, issuer := range []string{"http://id.acme.com", "", "https://", "https://u:p@id.acme.com", "https://id.acme.com?x"} {
		if _, err := e.s.SetCompanySignIn(e.ctx, joan, core.SetCompanySignInIn{Issuer: issuer, ClientID: "app", ClientSecret: "x"}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("issuer %q: %v", issuer, err)
		}
	}
	if _, err := e.s.GetSignIn(e.ctx, ana, struct{}{}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("a member read it: %v", err)
	}
	if _, err := e.s.SetDomain(e.ctx, joan, core.SetDomainIn{Domain: "acme.com", Remove: true}); err != nil {
		t.Fatal(err)
	}
	refused(joan, "newer@acme.com")
	if _, err := e.s.MemberForLogin(e.ctx, joan.Org, "new@acme.com", ""); err != nil {
		t.Errorf("a member lost access with the domain: %v", err)
	}
}

func TestAskToJoin(t *testing.T) {
	e := setup(t)
	var mail []string
	e.s.SendMail = func(to, subject, _ string, _ ...string) error { mail = append(mail, to+": "+subject); return nil }
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	e.domain(t, joan, "acme.com", "ask")
	ask := func(email string) {
		t.Helper()
		if err := e.s.CanSignIn(e.ctx, joan.Org, email); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.MemberForLogin(e.ctx, joan.Org, email, "Bo\nX"); !core.IsCode(err, core.ErrAsked) {
			t.Fatalf("%s: %v", email, err)
		}
	}
	ask("bo@acme.com")
	ask("BO@acme.com")
	ask("cy@acme.com")
	if want := []string{"admin@acme.test: bo@acme.com asks to join acme", "admin@acme.test: cy@acme.com asks to join acme"}; !slices.Equal(mail, want) {
		t.Errorf("mail: %q", mail)
	}
	out, err := e.s.GetSignIn(e.ctx, joan, struct{}{})
	if err != nil || len(out.Requests) != 2 || out.Requests[0].Name != "Bo X" {
		t.Fatalf("%+v %v", out.Requests, err)
	}
	bo, cy := out.Requests[0].ID, out.Requests[1].ID
	if _, err := e.s.DecideJoinRequest(e.ctx, ana, core.DecideIn{ID: bo, Approve: true}); !core.IsCode(err, core.ErrForbidden) {
		t.Errorf("a member let someone in: %v", err)
	}
	if _, err := e.s.DecideJoinRequest(e.ctx, joan, core.DecideIn{ID: bo, Approve: true}); err != nil {
		t.Fatal(err)
	}
	if out, err = e.s.DecideJoinRequest(e.ctx, joan, core.DecideIn{ID: cy}); err != nil || len(out.Requests) != 0 {
		t.Fatal(out, err)
	}
	if _, err := e.s.DecideJoinRequest(e.ctx, joan, core.DecideIn{ID: cy, Approve: true}); !core.IsCode(err, core.ErrNotFound) {
		t.Errorf("decided twice: %v", err)
	}
	if m, err := e.s.MemberForLogin(e.ctx, joan.Org, "bo@acme.com", ""); err != nil || m.Role != "member" {
		t.Errorf("approved: %+v %v", m, err)
	}
	mail = nil
	ask("cy@acme.com") // a no stays a no, without telling them or bothering the admins
	if out, _ = e.s.GetSignIn(e.ctx, joan, struct{}{}); len(out.Requests) != 0 || len(mail) != 0 {
		t.Errorf("asked again: %+v %q", out.Requests, mail)
	}
}

// A workspace that had set a domain before domains needed proof keeps letting its people join.
func TestEarlierDomainSettingKeepsWorking(t *testing.T) {
	admin := os.Getenv("HANDOFF_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("HANDOFF_TEST_DATABASE_URL not set")
	}
	e := setup(t)
	joan := e.org(t, "acme")
	b, err := os.ReadFile("../db/migrations/048_company_sign_in.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	// Back to how it was before the migration, then through its data step again.
	var name string
	if err := e.s.DB.Pool.QueryRow(e.ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(admin)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	c, err := pgx.ConnectConfig(e.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(e.ctx)
	if _, err := c.Exec(e.ctx, `ALTER TABLE orgs ADD COLUMN allowed_email_domain text; UPDATE orgs SET allowed_email_domain = 'Acme.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(e.ctx, sql[strings.LastIndex(sql, "DO $$"):]); err != nil {
		t.Fatal(err)
	}
	if m, err := e.s.MemberForLogin(e.ctx, joan.Org, "new@acme.com", ""); err != nil || m.Status != "active" {
		t.Errorf("%+v %v", m, err)
	}
}
