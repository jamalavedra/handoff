package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/auth"
)

// How people get into a workspace, besides an invite: the email domains it proved it owns, and the
// company's own sign-in (oidc.go), which it can require.

// ErrAsked: someone may not join on their own, and an admin was asked to let them in.
const ErrAsked = "asked_to_join"

type DomainOut struct {
	Domain      string `json:"domain"`
	Verified    bool   `json:"verified"`
	Joining     string `json:"joining" jsonschema:"what someone with this email domain can do once it's verified: open (join), ask (ask an admin) or closed (wait for an invite)"`
	RecordName  string `json:"record_name,omitempty" jsonschema:"the DNS TXT record that proves the company owns it"`
	RecordValue string `json:"record_value,omitempty"`
}

type JoinRequestOut struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
	At    string `json:"at"`
}

type SignInOut struct {
	Domains     []DomainOut      `json:"domains"`
	Issuer      string           `json:"issuer,omitempty" jsonschema:"the company's OpenID Connect provider"`
	ClientID    string           `json:"client_id,omitempty"`
	RedirectURL string           `json:"redirect_url" jsonschema:"what to register with the provider"`
	Worked      bool             `json:"worked" jsonschema:"someone has signed in through the provider as it's set now"`
	Required    bool             `json:"required"`
	Requests    []JoinRequestOut `json:"requests" jsonschema:"people asking to join"`
}

const (
	recordHost   = "_handoff."
	recordPrefix = "handoff-verification="
)

var domainName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])$`)

func cleanDomain(s string) (string, error) {
	d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "@")
	if len(d) > 240 || !domainName.MatchString(d) {
		return "", errf(ErrInvalid, "a domain looks like acme.com")
	}
	return d, nil
}

func emailDomain(email string) string {
	_, d, _ := strings.Cut(email, "@")
	return d
}

// runSignIn is run for what only admins may do with how people sign in; it answers with how it is now.
func (s *Service) runSignIn(ctx context.Context, p *Principal, fn func(c *call) error) (SignInOut, error) {
	var out SignInOut
	err := s.run(ctx, p, func(c *call) error {
		if !p.IsAdmin() {
			return errf(ErrForbidden, "only admins can change how people sign in")
		}
		if fn != nil {
			// Changes take turns, so what one relies on (a verified domain, a provider) stays while it's made.
			if _, err := c.tx.Exec(c.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('signin:' || $1, 0))`, p.Org.ID); err != nil {
				return err
			}
			if err := fn(c); err != nil {
				return err
			}
		}
		var err error
		out, err = c.signIn()
		return err
	})
	return out, err
}

func (c *call) signIn() (SignInOut, error) {
	out := SignInOut{Domains: []DomainOut{}, Requests: []JoinRequestOut{}, RedirectURL: c.s.companyRedirect(c.p.Org)}
	rows, err := c.tx.Query(c.ctx, `SELECT domain, verified_at IS NOT NULL, joining, token FROM org_domains ORDER BY created_at, domain`)
	if err != nil {
		return out, err
	}
	var d DomainOut
	var token string
	if _, err := pgx.ForEachRow(rows, []any{&d.Domain, &d.Verified, &d.Joining, &token}, func() error {
		o := d
		if !o.Verified {
			o.RecordName, o.RecordValue = recordHost+o.Domain, recordPrefix+token
		}
		out.Domains = append(out.Domains, o)
		return nil
	}); err != nil {
		return out, err
	}
	err = c.tx.QueryRow(c.ctx, `SELECT issuer, client_id, required, worked_at IS NOT NULL FROM company_sign_in`).Scan(&out.Issuer, &out.ClientID, &out.Required, &out.Worked)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if rows, err = c.tx.Query(c.ctx, `SELECT id::text, email, name, created_at FROM join_requests WHERE status = 'pending' ORDER BY created_at`); err != nil {
		return out, err
	}
	var r JoinRequestOut
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&r.ID, &r.Email, &r.Name, &at}, func() error {
		r.At = ts(&at)
		out.Requests = append(out.Requests, r)
		return nil
	})
	return out, err
}

func (s *Service) GetSignIn(ctx context.Context, p *Principal, _ struct{}) (SignInOut, error) {
	return s.runSignIn(ctx, p, nil)
}

type SetDomainIn struct {
	Domain  string `json:"domain" jsonschema:"an email domain, e.g. acme.com"`
	Joining string `json:"joining,omitempty" jsonschema:"open (default for a new one), ask or closed"`
	Remove  bool   `json:"remove,omitempty"`
}

// SetDomain adds an email domain, unproven, changes who may join with it, or removes it.
func (s *Service) SetDomain(ctx context.Context, p *Principal, in SetDomainIn) (SignInOut, error) {
	return s.runSignIn(ctx, p, func(c *call) error {
		d, err := cleanDomain(in.Domain)
		if err != nil {
			return err
		}
		if in.Remove {
			if _, err := c.tx.Exec(c.ctx, `DELETE FROM org_domains WHERE domain = $1`, d); err != nil {
				return err
			}
			var broken bool
			if err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM company_sign_in WHERE required) AND NOT EXISTS (SELECT 1 FROM org_domains WHERE verified_at IS NOT NULL)`).Scan(&broken); err != nil {
				return err
			}
			if broken {
				return errf(ErrConflict, "company sign-in is required and needs a verified domain; stop requiring it first")
			}
			return c.event("", "sign_in_changed", map[string]any{"domain_removed": d})
		}
		if in.Joining != "" && !slices.Contains([]string{"open", "ask", "closed"}, in.Joining) {
			return errf(ErrInvalid, "joining must be open, ask or closed")
		}
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO org_domains (org_id, domain, token, joining) VALUES ($1, $2, $3, coalesce(nullif($4, ''), 'open'))
			ON CONFLICT (org_id, domain) DO UPDATE SET joining = coalesce(nullif($4, ''), org_domains.joining)`, p.Org.ID, d, auth.NewToken(""), in.Joining); err != nil {
			return err
		}
		return c.event("", "sign_in_changed", map[string]any{"domain": d, "joining": in.Joining})
	})
}

type DomainIn struct {
	Domain string `json:"domain"`
}

// VerifyDomain looks for the TXT record that proves the company owns a domain.
func (s *Service) VerifyDomain(ctx context.Context, p *Principal, in DomainIn) (SignInOut, error) {
	d, err := cleanDomain(in.Domain)
	if err != nil && !p.IsGuest() {
		return SignInOut{}, err
	}
	now, err := s.GetSignIn(ctx, p, struct{}{})
	if err != nil {
		return now, err
	}
	i := slices.IndexFunc(now.Domains, func(x DomainOut) bool { return x.Domain == d })
	if i < 0 {
		return now, errf(ErrNotFound, "add %s first", d)
	}
	if now.Domains[i].Verified {
		return now, nil
	}
	lookup := s.LookupTXT
	if lookup == nil {
		lookup = net.DefaultResolver.LookupTXT
	}
	lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	name, value := now.Domains[i].RecordName, now.Domains[i].RecordValue
	found, err := lookup(lctx, name)
	if !slices.ContainsFunc(found, func(r string) bool { return strings.TrimSpace(r) == value }) {
		slog.Info("domain not verified", "domain", d, "records", len(found), "err", err)
		return now, errf(ErrInvalid, "there's no TXT record at %s with that value yet; a new one can take a while to show", name)
	}
	return s.runSignIn(ctx, p, func(c *call) error {
		// Only the domain as it was looked up: one removed and added again has another value to prove.
		tag, err := c.tx.Exec(c.ctx, `UPDATE org_domains SET verified_at = now() WHERE domain = $1 AND $2 = $3 || token`, d, value, recordPrefix)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errf(ErrConflict, "%s changed meanwhile; try again", d)
		}
		return c.event("", "sign_in_changed", map[string]any{"domain_verified": d})
	})
}

type RequireCompanyIn struct {
	Required bool `json:"required"`
}

// RequireCompanySignIn makes the company's provider the only way in for members with an address on its
// verified domains. Admins keep their email links, so a provider that breaks, or is set up wrong, locks
// none out; guests and members with another address, whom the provider can't vouch for, keep theirs.
func (s *Service) RequireCompanySignIn(ctx context.Context, p *Principal, in RequireCompanyIn) (SignInOut, error) {
	return s.runSignIn(ctx, p, func(c *call) error {
		if in.Required {
			var set, worked, domain bool
			if err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM company_sign_in), EXISTS (SELECT 1 FROM company_sign_in WHERE worked_at IS NOT NULL),
				EXISTS (SELECT 1 FROM org_domains WHERE verified_at IS NOT NULL)`).Scan(&set, &worked, &domain); err != nil {
				return err
			}
			switch {
			case !set:
				return errf(ErrInvalid, "set up company sign-in first")
			case !domain:
				return errf(ErrInvalid, "verify your company's email domain first")
			case !worked:
				return errf(ErrInvalid, "sign in with it once first, to know that it works")
			}
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE company_sign_in SET required = $1, updated_at = now()`, in.Required); err != nil {
			return err
		}
		// Everyone it's required of now signs in again, with it.
		if _, err := c.tx.Exec(c.ctx, `DELETE FROM sessions s USING members m WHERE m.org_id = s.org_id AND m.id = s.member_id AND NOT s.company AND `+auth.NeedsCompany); err != nil {
			return err
		}
		return c.event("", "sign_in_changed", map[string]any{"required": in.Required})
	})
}

// SignInOptions is what the sign-in page offers: whether the company's own sign-in is set up, and
// whether members have to use it.
func (s *Service) SignInOptions(ctx context.Context, org *Org) (company, required bool, err error) {
	err = s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM org_domains WHERE verified_at IS NOT NULL), required FROM company_sign_in`).Scan(&company, &required)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	return company, required, err
}

// domainJoining is what someone new with this address may do: open, ask, closed, or "" for a domain the
// workspace hasn't proven.
func domainJoining(ctx context.Context, tx pgx.Tx, email string) (string, error) {
	var j string
	err := tx.QueryRow(ctx, `SELECT joining FROM org_domains WHERE domain = $1 AND verified_at IS NOT NULL`, emailDomain(email)).Scan(&j)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return j, err
}

// askToJoin records that someone wants in, and reports whether that's news. A no stays a no.
func askToJoin(ctx context.Context, tx pgx.Tx, org, email, name string) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO join_requests (org_id, email, name) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, org, email, clip(oneLine(name), 80))
	return err == nil && tag.RowsAffected() > 0, err
}

// tellAdmins emails the admins that someone asks to join.
func (s *Service) tellAdmins(ctx context.Context, org *Org, email string) {
	if s.SendMail == nil {
		return
	}
	var admins []string
	err := s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT email FROM members WHERE kind = 'human' AND role = 'admin' AND status = 'active'`)
		if err != nil {
			return err
		}
		admins, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	for _, a := range admins {
		if serr := s.SendMail(a, email+" asks to join "+oneLine(org.Name), fmt.Sprintf("%s wants to join %s on Handoff.\n\nLet them in or not: %s/settings\n", email, oneLine(org.Name), s.OrgURL(org))); serr != nil {
			err = serr
		}
	}
	if err != nil {
		slog.Error("join request: email", "org", org.Slug, "err", err)
	}
}

// DecideJoinRequest lets someone who asked in as a member, or not.
func (s *Service) DecideJoinRequest(ctx context.Context, p *Principal, in DecideIn) (SignInOut, error) {
	var email string
	out, err := s.runSignIn(ctx, p, func(c *call) error {
		status := "declined"
		if in.Approve {
			status = "approved"
		}
		var name string
		err := c.tx.QueryRow(c.ctx, `UPDATE join_requests SET status = $2, decided_at = now(), decided_by = $3 WHERE id::text = $1 AND status = 'pending'
			RETURNING email, name`, in.ID, status, p.Member.ID).Scan(&email, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(ErrNotFound, "no such request, or it was answered already")
		}
		if err != nil || !in.Approve {
			return err
		}
		if name == "" {
			name, _, _ = strings.Cut(email, "@")
		}
		// Someone invited or shared a task with meanwhile keeps what they have, unless that's a guest's.
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO members (org_id, kind, name, email, status) VALUES ($1, 'human', $2, $3, 'invited')
			ON CONFLICT (org_id, lower(email)) WHERE kind = 'human' DO UPDATE SET role = 'member' WHERE members.role = 'guest'`, p.Org.ID, name, email); err != nil {
			return err
		}
		return c.event("", "member_invited", map[string]any{"email": email, "role": "member", "asked": true})
	})
	if err == nil && in.Approve && s.SendMail != nil {
		if merr := s.SendMail(email, "You're in: "+oneLine(p.Org.Name)+" on Handoff", fmt.Sprintf("%s let you join %s on Handoff.\n\nSign in: %s\n", p.Member.Name, oneLine(p.Org.Name), s.OrgURL(p.Org))); merr != nil {
			slog.Error("join request: email", "org", p.Org.Slug, "err", merr)
		}
	}
	return out, err
}
