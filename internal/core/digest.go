package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The daily email: one a day, from digestHour in the person's timezone, listing what's unread in their
// inbox. It's off until they turn it on, and not sent on a day nothing new came in.

const (
	digestHour = "08:00"
	digestRows = 20
)

// RunDigests sends the daily emails that are due until ctx ends.
func (s *Service) RunDigests(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.SendDigests(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

type digestJob struct {
	member string
	since  time.Time
}

// SendDigests sends every daily email that's due now.
func (s *Service) SendDigests(ctx context.Context) {
	if s.SendMail == nil {
		return
	}
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+orgCols+` FROM orgs`)
	if err != nil {
		slog.Error("daily email", "err", err)
		return
	}
	orgs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Org, error) { return scanOrg(r) })
	if err != nil {
		slog.Error("daily email", "err", err)
		return
	}
	for _, org := range orgs {
		var jobs []digestJob
		// Marked sent first: a crash or a broken mail server costs a day's email, never sends it over and over.
		err := s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `WITH due AS (SELECT n.member_id, n.digest_at FROM notification_settings n
					JOIN members m ON m.org_id = n.org_id AND m.id = n.member_id AND m.status = 'active'
					CROSS JOIN LATERAL (SELECT coalesce(nullif(m.timezone, ''), 'UTC') AS tz) z
					WHERE n.digest AND to_char(now() AT TIME ZONE z.tz, 'HH24:MI') >= $1
						AND (n.digest_at AT TIME ZONE z.tz)::date < (now() AT TIME ZONE z.tz)::date FOR UPDATE OF n SKIP LOCKED)
				UPDATE notification_settings s SET digest_at = now() FROM due WHERE s.member_id = due.member_id
				RETURNING due.member_id::text, due.digest_at`, digestHour)
			if err != nil {
				return err
			}
			jobs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (digestJob, error) {
				var j digestJob
				return j, r.Scan(&j.member, &j.since)
			})
			return err
		})
		if err != nil {
			slog.Error("daily email", "org", org.Slug, "err", err)
			continue
		}
		for _, j := range jobs {
			if err := s.sendDigest(ctx, org, j); err != nil && !IsCode(err, ErrForbidden) {
				slog.Error("daily email", "org", org.Slug, "member", j.member, "err", err)
			}
		}
	}
}

func (s *Service) sendDigest(ctx context.Context, org *Org, j digestJob) error {
	p, err := s.Principal(ctx, org, j.member, "digest")
	if err != nil {
		return err
	}
	in, err := s.Inbox(ctx, p, InboxIn{Unread: true})
	if err != nil {
		return err
	}
	if len(in.Notifications) == 0 || in.Notifications[0].At < ts(&j.since) {
		return nil
	}
	base := s.OrgURL(org)
	var b strings.Builder
	fmt.Fprintf(&b, "Unread in %s:\n\n", oneLine(org.Name))
	for i, n := range in.Notifications {
		if i == digestRows {
			fmt.Fprintf(&b, "And %d more: %s/notifications\n\n", in.Unread-digestRows, base)
			break
		}
		link := base + "/tasks/" + n.TaskID
		if n.NoteID != "" {
			link = base + "/notes/" + n.NoteID
		}
		fmt.Fprintf(&b, "- %s %s “%s”", n.Actor.Name, map[string]string{"mention": "mentioned you in", "assigned": "gave you", "approval": "needs your approval on",
			"agent_done": "finished", "followed": "changed"}[n.Kind], oneLine(n.TaskTitle))
		if n.Kind != "assigned" && n.Excerpt != "" {
			b.WriteString(": " + oneLine(n.Excerpt))
		}
		fmt.Fprintf(&b, "\n  %s\n\n", link)
	}
	stop := base + "/unsubscribe?" + url.Values{"m": {j.member}, "s": {s.digestSignature(org.ID, j.member)}}.Encode()
	fmt.Fprintf(&b, "You get this once a day because you turned it on. Stop it: %s\n", stop)
	what := "1 unread thing"
	if in.Unread != 1 {
		what = fmt.Sprintf("%d unread things", in.Unread)
	}
	// Mail apps show their own unsubscribe button for these, which posts to the address (RFC 8058).
	return s.SendMail(p.Member.Email, what+" in "+oneLine(org.Name), b.String(), "List-Unsubscribe: <"+stop+">", "List-Unsubscribe-Post: List-Unsubscribe=One-Click")
}

func (s *Service) digestSignature(org, member string) string {
	m := hmac.New(sha256.New, s.Cfg.Secret)
	m.Write([]byte("handoff daily email\x00" + org + "\x00" + member))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// StopDigest turns the daily email off from the link in it, which needs no sign-in: it's signed, and
// this is all it can do.
func (s *Service) StopDigest(ctx context.Context, org *Org, member, signature string) error {
	if !hmac.Equal([]byte(signature), []byte(s.digestSignature(org.ID, member))) {
		return errf(ErrInvalid, "this link isn't complete; turn the daily email off in Settings")
	}
	return s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE notification_settings SET digest = false WHERE member_id::text = $1`, member)
		return err
	})
}
