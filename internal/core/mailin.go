package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"log/slog"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/config"
)

// Mail to Handoff: a mail forwarded to a person's secret address becomes a task of theirs, on a project
// only they see. The mail provider posts the raw message, signed (server/mailin.go). Knowing the address
// isn't enough: the sender must be the person or someone they trust, and not one the provider's own check
// says is forged.

const maxTrusted = 50

type MailAddressOut struct {
	Enabled   bool     `json:"enabled" jsonschema:"whether this server receives mail"`
	Address   string   `json:"address,omitempty" jsonschema:"your secret address; empty when it's off"`
	Trusted   []string `json:"trusted" jsonschema:"who else may write to it: addresses, or @domain for everyone there"`
	ProjectID string   `json:"project_id,omitempty"`
}

type SetMailAddressIn struct {
	Action  string   `json:"action" jsonschema:"on, replace (a new address; the old one stops working), off, or trust"`
	Trusted []string `json:"trusted,omitempty" jsonschema:"with trust: everyone else who may write to it, replacing the list"`
}

func (s *Service) mailOn() bool { return s.Cfg.MailDomain != "" && s.Cfg.MailSecret != "" }

func (s *Service) GetMailAddress(ctx context.Context, p *Principal, _ struct{}) (MailAddressOut, error) {
	out := MailAddressOut{Enabled: s.mailOn(), Trusted: []string{}}
	if err := p.requirePerson(); err != nil || !out.Enabled {
		return out, err
	}
	err := s.run(ctx, p, func(c *call) error {
		var sealed []byte
		err := c.tx.QueryRow(c.ctx, `SELECT token, trusted, project_id::text FROM mail_addresses WHERE member_id = $1`, p.Member.ID).Scan(&sealed, &out.Trusted, &out.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		token, err := s.unseal(sealed)
		if err != nil {
			return errf(ErrInvalid, "your address can't be read (was HANDOFF_SECRET changed?); replace it")
		}
		out.Address = p.Org.Slug + "-" + string(token) + "@" + s.Cfg.MailDomain
		return nil
	})
	return out, err
}

func (s *Service) SetMailAddress(ctx context.Context, p *Principal, in SetMailAddressIn) (MailAddressOut, error) {
	if err := p.requirePerson(); err != nil {
		return MailAddressOut{}, err
	}
	if !s.mailOn() {
		return MailAddressOut{}, errf(ErrInvalid, "this server doesn't receive mail (HANDOFF_MAIL_DOMAIN, HANDOFF_MAIL_SECRET)")
	}
	err := s.run(ctx, p, func(c *call) error {
		switch in.Action {
		case "on", "replace":
			raw := make([]byte, 15)
			if _, err := rand.Read(raw); err != nil {
				return err
			}
			token := strings.ToLower(base32.StdEncoding.EncodeToString(raw)) // 24 characters, 120 bits
			sealed, err := s.seal([]byte(token))
			if err != nil {
				return err
			}
			project, _, err := c.personalProject("Forwarded mail", "📨")
			if err != nil {
				return err
			}
			hash := sha256.Sum256([]byte(token))
			_, err = c.tx.Exec(c.ctx, `INSERT INTO mail_addresses (org_id, member_id, token_hash, token, project_id) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (org_id, member_id) DO UPDATE SET token_hash = $3, token = $4 WHERE $6`, p.Org.ID, p.Member.ID, hash[:], sealed, project, in.Action == "replace")
			return err
		case "off":
			_, err := c.tx.Exec(c.ctx, `DELETE FROM mail_addresses WHERE member_id = $1`, p.Member.ID)
			return err
		case "trust":
			trusted, err := cleanTrusted(in.Trusted)
			if err != nil {
				return err
			}
			tag, err := c.tx.Exec(c.ctx, `UPDATE mail_addresses SET trusted = $2 WHERE member_id = $1`, p.Member.ID, trusted)
			if err == nil && tag.RowsAffected() == 0 {
				return errf(ErrInvalid, "turn your address on first")
			}
			return err
		}
		return errf(ErrInvalid, "action must be on, replace, off or trust")
	})
	if err != nil {
		return MailAddressOut{}, err
	}
	return s.GetMailAddress(ctx, p, struct{}{})
}

func cleanTrusted(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		if t = strings.ToLower(strings.TrimSpace(t)); t == "" || slices.Contains(out, t) {
			continue
		}
		full := t
		if strings.HasPrefix(t, "@") {
			full = "x" + t
		}
		if a, err := mail.ParseAddress(full); err != nil || a.Address != full || len(t) > 254 {
			return nil, errf(ErrInvalid, "%q isn't an email address or @domain", clip(t, 80))
		}
		out = append(out, t)
	}
	if len(out) > maxTrusted {
		return nil, errf(ErrInvalid, "at most %d trusted senders", maxTrusted)
	}
	return out, nil
}

// errMailRefused is all a refused mail gets back, whatever the reason: which addresses exist is a secret.
var errMailRefused = errf(ErrForbidden, "not accepted")

// ReceiveMail makes a task of a raw message (RFC 5322) addressed to someone's secret address, or returns the
// one it already made. envelopeTo is the recipient when the provider gives it apart from the message.
func (s *Service) ReceiveMail(ctx context.Context, raw []byte, envelopeTo string) (string, error) {
	refuse := func(why string) (string, error) {
		slog.Info("mail refused", "why", why)
		return "", errMailRefused
	}
	m, err := readMail(raw)
	if err != nil {
		return refuse("not a readable message")
	}
	p, sealedTo, err := s.mailRecipient(ctx, append([]string{envelopeTo}, m.to...))
	if err != nil {
		return "", err
	}
	if p == nil {
		return refuse("no such address")
	}
	if !strings.EqualFold(m.from, p.Member.Email) && !slices.ContainsFunc(sealedTo.trusted, func(t string) bool {
		return t == m.from || (strings.HasPrefix(t, "@") && strings.HasSuffix(m.from, t))
	}) {
		return refuse("the sender isn't trusted")
	}
	if m.forged {
		return refuse("the sender failed DMARC")
	}
	var task string
	err = s.run(ctx, p, func(c *call) error {
		// One message at a time per person, so the same one arriving twice at once is one task.
		if _, err := c.tx.Exec(c.ctx, `SELECT 1 FROM mail_addresses WHERE member_id = $1 FOR UPDATE`, p.Member.ID); err != nil {
			return err
		}
		err := c.tx.QueryRow(c.ctx, `SELECT task_id FROM mail_received WHERE member_id = $1 AND message = $2`, p.Member.ID, m.key).Scan(&task)
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		project := sealedTo.project
		if !c.canSeeProject(project) {
			return errf(ErrInvalid, "the project for forwarded mail is gone")
		}
		if task, _, err = c.createOne(NewTask{Title: m.title(), Project: project, Assignee: p.Member.ID}); err != nil {
			return err
		}
		var left []string
		for i, f := range m.files {
			kind := fileType(f.name, f.data)
			if kind == "" || len(f.data) == 0 || len(f.data) > MaxFileBytes || i >= maxMailFiles {
				left = append(left, f.name)
				continue
			}
			if _, err := c.addAttachment(FileParent{Task: task}, nil, f.name, kind, f.data); IsCode(err, ErrTooLarge) {
				left = append(left, f.name)
			} else if err != nil {
				return err
			}
		}
		body := noLinks.Replace(clip(m.text(), mailBodyChars))
		if len(left) > 0 {
			body += "\n\nNot attached (too big, or a kind of file Handoff doesn't take): " + noLinks.Replace(clip(strings.Join(left, ", "), 1000))
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE tasks SET body = $2 WHERE id = $1`, task, strings.TrimSpace(body)); err != nil {
			return err
		}
		_, err = c.tx.Exec(c.ctx, `INSERT INTO mail_received (org_id, member_id, message, task_id) VALUES ($1, $2, $3, $4)`, p.Org.ID, p.Member.ID, m.key, task)
		return err
	})
	return task, err
}

type mailTarget struct {
	trusted []string
	project string
}

var mailLocal = regexp.MustCompile(`^(.+)-([a-z2-7]{24})$`)

// mailRecipient is whose address is among these, or nil.
func (s *Service) mailRecipient(ctx context.Context, to []string) (*Principal, mailTarget, error) {
	var t mailTarget
	for _, a := range to[:min(len(to), 50)] {
		local, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(a)), "@")
		parts := mailLocal.FindStringSubmatch(local)
		if domain != s.Cfg.MailDomain || parts == nil || !config.ValidSlug(parts[1]) {
			continue
		}
		org, err := s.OrgBySlug(ctx, parts[1])
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, t, err
		}
		hash := sha256.Sum256([]byte(parts[2]))
		var member string
		err = s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT member_id::text, trusted, project_id::text FROM mail_addresses WHERE token_hash = $1`, hash[:]).Scan(&member, &t.trusted, &t.project)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, t, err
		}
		p, err := s.Principal(ctx, org, member, "mail")
		if IsCode(err, ErrForbidden) || (err == nil && p.requirePerson() != nil) {
			continue // they left, or became a guest
		}
		return p, t, err
	}
	return nil, t, nil
}

var forwardPrefix = regexp.MustCompile(`(?i)^((fwd?|wg|tr|rv|enc|i)\s*:\s*)+`)

func (m *inMail) title() string {
	t := titleFrom(forwardPrefix.ReplaceAllString(oneLine(m.subject), ""))
	if t == "" {
		t = titleFrom("Mail from " + m.from)
	}
	return t
}
