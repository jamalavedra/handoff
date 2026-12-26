package core

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/auth"
)

// Push notifications for the phone apps. A notification for someone with a registered phone is marked
// push_after in the transaction that makes it, and a worker sends it once that commits: through Apple's
// service (APNs, a token key) or Google's (FCM HTTP v1, a service account). What it says and whether it
// still goes out are decided when it's sent, by what the person can see then.

const (
	maxDevices = 20             // per member; the longest unused go first
	pushMaxAge = time.Hour      // older than this, a push is only noise
	pushExpiry = 24 * time.Hour // how long the service keeps trying a phone that's off
)

var (
	iosToken     = regexp.MustCompile(`^[0-9a-fA-F]{32,256}$`)
	androidToken = regexp.MustCompile(`^[0-9A-Za-z_:.\-]{20,}$`)
)

type RegisterDeviceIn struct {
	Platform    string `json:"platform" jsonschema:"ios or android"`
	Token       string `json:"token" jsonschema:"the push token the phone got from its system"`
	Environment string `json:"environment,omitempty" jsonschema:"for ios: production (default) or sandbox, for an app built for development"`
}

type DeviceOut struct {
	Registered bool `json:"registered"`
}

// RegisterDevice sends the caller's push notifications to this phone from now on, and nobody else's.
func (s *Service) RegisterDevice(ctx context.Context, p *Principal, in RegisterDeviceIn) (DeviceOut, error) {
	var out DeviceOut
	if p.Session == nil {
		return out, errf(ErrInvalid, "sign in on the phone first")
	}
	err := s.runShared(ctx, p, func(c *call) error {
		tok := strings.TrimSpace(in.Token)
		env := "production"
		switch in.Platform {
		case "ios":
			if !iosToken.MatchString(tok) {
				return errf(ErrInvalid, "token must be the device token in hexadecimal")
			}
			switch in.Environment {
			case "", "production":
			case "sandbox", "development": // development is what the app's entitlement calls it
				env = "sandbox"
			default:
				return errf(ErrInvalid, "environment must be production or sandbox")
			}
		case "android":
			if len(tok) > 2000 || !androidToken.MatchString(tok) {
				return errf(ErrInvalid, "token must be the registration token from the phone")
			}
		default:
			return errf(ErrInvalid, "platform must be ios or android")
		}
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO devices (org_id, token, member_id, platform, environment, session_hash) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (org_id, token) DO UPDATE SET member_id = EXCLUDED.member_id, session_hash = EXCLUDED.session_hash, platform = EXCLUDED.platform,
				environment = EXCLUDED.environment, registered_at = clock_timestamp()`, p.Org.ID, tok, p.Member.ID, in.Platform, env, p.Session); err != nil {
			return err
		}
		out.Registered = true
		_, err := c.tx.Exec(c.ctx, `DELETE FROM devices WHERE member_id = $1 AND token NOT IN
			(SELECT token FROM devices WHERE member_id = $1 ORDER BY registered_at DESC LIMIT $2)`, p.Member.ID, maxDevices)
		return err
	})
	return out, err
}

type UnregisterDeviceIn struct {
	Token string `json:"token"`
}

// UnregisterDevice stops the caller's push notifications on a phone. One they don't have is no error.
func (s *Service) UnregisterDevice(ctx context.Context, p *Principal, in UnregisterDeviceIn) (DeviceOut, error) {
	return DeviceOut{}, s.runShared(ctx, p, func(c *call) error {
		_, err := c.tx.Exec(c.ctx, `DELETE FROM devices WHERE member_id = $1 AND token = $2`, p.Member.ID, strings.TrimSpace(in.Token))
		return err
	})
}

// ---- what a person wants to hear ----

// pushKinds are what a push can be about. input is an assignment too: the agent handed the task back
// and waits for the person's answer.
var pushKinds = []string{"mention", "assigned", "input", "approval", "agent_done"}

type NotificationSettings struct {
	Push      map[string]bool `json:"push" jsonschema:"which kinds are pushed to your phone: mention, assigned, input (an agent needs your answer), approval, agent_done"`
	QuietFrom string          `json:"quiet_from" jsonschema:"HH:MM in your timezone: no push from then to quiet_to; both empty for none"`
	QuietTo   string          `json:"quiet_to"`
	Timezone  string          `json:"timezone"`
	Devices   int             `json:"devices" jsonschema:"phones you get push on"`
	Digest    bool            `json:"digest" jsonschema:"one email a day with what is unread"`
	Available bool            `json:"push_available" jsonschema:"this server can send push notifications"`
}

func (c *call) notificationSettings(m *Member) (NotificationSettings, error) {
	out := NotificationSettings{Push: map[string]bool{}, Timezone: m.Timezone, Available: c.s.pushOn()}
	if out.Timezone == "" {
		out.Timezone = "UTC"
	}
	var off []string
	err := c.tx.QueryRow(c.ctx, `SELECT push_off, quiet_from, quiet_to, digest FROM notification_settings WHERE member_id = $1`, m.ID).
		Scan(&off, &out.QuietFrom, &out.QuietTo, &out.Digest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	for _, k := range pushKinds {
		out.Push[k] = !slices.Contains(off, k)
	}
	return out, c.tx.QueryRow(c.ctx, `SELECT count(*) FROM devices WHERE member_id = $1`, m.ID).Scan(&out.Devices)
}

func (s *Service) GetNotificationSettings(ctx context.Context, p *Principal, _ struct{}) (NotificationSettings, error) {
	var out NotificationSettings
	err := s.run(ctx, p, func(c *call) (err error) {
		out, err = c.notificationSettings(p.Member)
		return err
	})
	return out, err
}

type SetNotificationSettingsIn struct {
	Push      map[string]bool `json:"push,omitempty" jsonschema:"kinds to turn on or off; the ones left out stay as they are"`
	QuietFrom *string         `json:"quiet_from,omitempty" jsonschema:"HH:MM; empty, with quiet_to, for no quiet hours"`
	QuietTo   *string         `json:"quiet_to,omitempty"`
	Digest    *bool           `json:"digest,omitempty" jsonschema:"one email a day, in the morning, with what is unread"`
}

// SetNotificationSettings changes the caller's own settings, only what's given.
func (s *Service) SetNotificationSettings(ctx context.Context, p *Principal, in SetNotificationSettingsIn) (NotificationSettings, error) {
	var out NotificationSettings
	err := s.run(ctx, p, func(c *call) error {
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO notification_settings (org_id, member_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, p.Org.ID, p.Member.ID); err != nil {
			return err
		}
		var off []string
		var from, to string
		if err := c.tx.QueryRow(c.ctx, `SELECT push_off, quiet_from, quiet_to FROM notification_settings WHERE member_id = $1 FOR UPDATE`, p.Member.ID).
			Scan(&off, &from, &to); err != nil {
			return err
		}
		for k, on := range in.Push {
			if !slices.Contains(pushKinds, k) {
				return errf(ErrInvalid, "unknown kind of push %q: use %s", k, strings.Join(pushKinds, ", "))
			}
			off = slices.DeleteFunc(off, func(x string) bool { return x == k })
			if !on {
				off = append(off, k)
			}
		}
		if in.QuietFrom != nil {
			from = strings.TrimSpace(*in.QuietFrom)
		}
		if in.QuietTo != nil {
			to = strings.TrimSpace(*in.QuietTo)
		}
		if (from == "") != (to == "") || from != "" && (!clockTime.MatchString(from) || !clockTime.MatchString(to) || from == to) {
			return errf(ErrInvalid, "quiet hours need a start and a different end, like 22:00 and 08:00")
		}
		if _, err := c.tx.Exec(c.ctx, `UPDATE notification_settings SET push_off = $2, quiet_from = $3, quiet_to = $4,
			digest_at = CASE WHEN $5 AND NOT digest THEN now() ELSE digest_at END, digest = coalesce($5, digest) WHERE member_id = $1`,
			p.Member.ID, nonNil(off), from, to, in.Digest); err != nil {
			return err
		}
		var err error
		out, err = c.notificationSettings(p.Member)
		return err
	})
	return out, err
}

// quiet reports whether now (HH:MM) is in the quiet hours, which may run past midnight.
func (n NotificationSettings) quiet(now string) bool {
	if n.QuietFrom == "" {
		return false
	}
	if n.QuietFrom < n.QuietTo {
		return now >= n.QuietFrom && now < n.QuietTo
	}
	return now >= n.QuietFrom || now < n.QuietTo
}

// ---- sending ----

func (s *Service) pushOn() bool { return s.Cfg.APNS != nil || s.Cfg.FCM != nil }

// reachesGuest: a guest only hears about a task shared with them, and only on a phone.
func (c *call) reachesGuest(to *Member, taskID string) (bool, error) {
	var ok bool
	err := c.tx.QueryRow(c.ctx, `SELECT EXISTS (SELECT 1 FROM task_shares WHERE member_id = $1 AND task_id = $2 AND revoked_at IS NULL)
		AND EXISTS (SELECT 1 FROM devices WHERE member_id = $1)`, to.ID, taskID).Scan(&ok)
	return ok && c.s.pushOn(), err
}

func (s *Service) wakePush() {
	select {
	case s.pushWake <- struct{}{}:
	default:
	}
}

// RunPush sends push notifications until ctx ends. The tick finds what a crash or another server left.
func (s *Service) RunPush(ctx context.Context) {
	if !s.pushOn() {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		s.DeliverPush(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.pushWake:
		}
	}
}

// DeliverPush sends every push that's waiting, a few at a time.
func (s *Service) DeliverPush(ctx context.Context) {
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+orgCols+` FROM orgs`)
	if err != nil {
		slog.Error("push", "err", err)
		return
	}
	orgs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Org, error) { return scanOrg(r) })
	if err != nil {
		slog.Error("push", "err", err)
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, org := range orgs {
		for _, n := range s.claimPushes(ctx, org.ID) {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				s.pushOne(ctx, org, n)
			})
		}
	}
	wg.Wait()
}

type pushJob struct {
	id                                       int64
	member, kind, task, note, actor, excerpt string
}

// claimPushes takes a workspace's waiting pushes for 5 minutes, which covers sending them with retries.
func (s *Service) claimPushes(ctx context.Context, org string) []pushJob {
	var jobs []pushJob
	err := s.DB.InOrg(ctx, org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE notifications SET push_after = NULL WHERE push_after IS NOT NULL
			AND (read_at IS NOT NULL OR created_at < now() - make_interval(secs => $1))`, pushMaxAge.Seconds()); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE notifications SET push_after = now() + interval '5 minutes' WHERE id IN
				(SELECT id FROM notifications WHERE push_after <= now() ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED)
			RETURNING id, member_id::text, kind, coalesce(task_id, ''), coalesce(note_id, ''), actor_id::text, excerpt`)
		if err != nil {
			return err
		}
		jobs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (pushJob, error) {
			var j pushJob
			return j, r.Scan(&j.id, &j.member, &j.kind, &j.task, &j.note, &j.actor, &j.excerpt)
		})
		return err
	})
	if err != nil {
		slog.Error("push: claim", "org", org, "err", err)
	}
	return jobs
}

type device struct {
	token, platform, environment string
}

// pushMessage is what a phone shows, and the {task, kind} its app opens. One about a note has an empty
// task and its note's id besides.
type pushMessage struct {
	ID                            int64
	Title, Body, Task, Kind, Note string
}

func (m pushMessage) data() map[string]string {
	d := map[string]string{"task": m.Task, "kind": m.Kind}
	if m.Note != "" {
		d["note"] = m.Note
	}
	return d
}

func (s *Service) pushOne(ctx context.Context, org *Org, j pushJob) {
	msg, devices, err := s.preparePush(ctx, org, j)
	if err != nil && !IsCode(err, ErrForbidden) && !IsCode(err, ErrNotFound) {
		slog.Error("push: prepare", "notification", j.id, "err", err)
		return // the claim runs out and it's tried again
	}
	var gone []string
	start := time.Now()
	for _, d := range devices {
		if s.sendPush(ctx, d, msg) {
			gone = append(gone, d.token)
		}
	}
	err = s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		// One registered again while this was being sent is alive.
		if _, err := tx.Exec(ctx, `DELETE FROM devices WHERE token = ANY($1) AND registered_at < $2`, gone, start); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE notifications SET push_after = NULL WHERE id = $1`, j.id)
		return err
	})
	if err != nil {
		slog.Error("push: record", "notification", j.id, "err", err)
	}
}

// preparePush writes the message and lists the phones it goes to: none when the person can't see the
// task any more, doesn't want this kind, has quiet hours, or has the task open.
func (s *Service) preparePush(ctx context.Context, org *Org, j pushJob) (pushMessage, []device, error) {
	msg := pushMessage{ID: j.id, Task: j.task, Kind: j.kind, Note: j.note}
	var out []device
	p, err := s.Principal(ctx, org, j.member, "push")
	if err != nil {
		return msg, nil, err
	}
	err = s.runShared(ctx, p, func(c *call) error {
		actor := c.ref(j.actor)
		open := `SELECT EXISTS (SELECT 1 FROM presence WHERE task_id = $1 AND member_id = $2 AND here_until > now())`
		about, title := j.task, ""
		if j.note != "" {
			n, err := c.getNote(j.note, false, false)
			if err != nil {
				return err
			}
			about, title = j.note, n.Title
			open = `SELECT EXISTS (SELECT 1 FROM note_presence WHERE note_id = $1 AND member_id = $2 AND here_until > now())`
		} else {
			t, err := c.getTask(j.task, false, false)
			if err != nil {
				return err
			}
			title = t.Title
			if j.kind == "assigned" && t.WaitingOn == j.member && actor.Kind == "agent" {
				msg.Kind, j.excerpt = "input", excerpt(oneLine(t.AgentNote))
			}
		}
		if !slices.Contains(pushKinds, msg.Kind) {
			return nil
		}
		set, err := c.notificationSettings(p.Member)
		if err != nil || !set.Push[msg.Kind] || set.quiet(p.Member.now().Format("15:04")) {
			return err
		}
		var here bool
		if err := c.tx.QueryRow(c.ctx, open, about, p.Member.ID).Scan(&here); err != nil || here {
			return err
		}
		msg.Title = fmt.Sprintf(map[string]string{"mention": "%s mentioned you", "assigned": "%s gave you a task", "input": "%s needs your input",
			"approval": "%s needs your approval", "agent_done": "%s finished what you asked"}[msg.Kind], actor.Name)
		msg.Body = title
		if msg.Kind != "assigned" && j.excerpt != "" {
			msg.Body += "\n" + j.excerpt
		}
		rows, err := c.tx.Query(c.ctx, `SELECT d.token, d.platform, d.environment FROM devices d JOIN `+auth.LiveSessions+` ON s.token_hash = d.session_hash WHERE d.member_id = $1`, p.Member.ID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (device, error) {
			var d device
			return d, r.Scan(&d.token, &d.platform, &d.environment)
		})
		return err
	})
	return msg, out, err
}

// sendPush sends to one phone, trying again when the service is busy. It reports whether the service
// says the token is gone.
func (s *Service) sendPush(ctx context.Context, d device, msg pushMessage) (gone bool) {
	send := s.sendAPNS
	if d.platform == "android" {
		send = s.sendFCM
	}
	var err error
	for try := range 3 {
		var again bool
		if gone, again, err = send(ctx, d, msg); !again {
			break
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second << (2 * try)):
		}
	}
	if err != nil && !gone {
		slog.Warn("push: not sent", "platform", d.platform, "notification", msg.ID, "err", err)
	}
	return gone
}

var pushHTTP = &http.Client{Timeout: 15 * time.Second}

// pushDo posts to a push service and reads its answer.
func (s *Service) pushDo(req *http.Request) (int, []byte, error) {
	client := pushHTTP
	if s.OutboundHTTP != nil {
		client = s.OutboundHTTP
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, b, err
}

func busy(status int) bool { return status == http.StatusTooManyRequests || status >= 500 }

func (s *Service) sendAPNS(ctx context.Context, d device, msg pushMessage) (gone, again bool, err error) {
	if s.Cfg.APNS == nil {
		return false, false, nil
	}
	tok, err := s.apnsToken()
	if err != nil {
		return false, false, err
	}
	host := "https://api.push.apple.com"
	if d.environment == "sandbox" {
		host = "https://api.sandbox.push.apple.com"
	}
	payload := map[string]any{"aps": map[string]any{"alert": map[string]string{"title": msg.Title, "body": msg.Body}, "sound": "default", "thread-id": msg.Task + msg.Note}}
	for k, v := range msg.data() {
		payload[k] = v
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+d.token, bytes.NewReader(body))
	if err != nil {
		return false, false, err
	}
	req.Header.Set("Authorization", "bearer "+tok)
	req.Header.Set("Apns-Topic", s.Cfg.APNS.Topic)
	req.Header.Set("Apns-Push-Type", "alert")
	req.Header.Set("Apns-Priority", "10")
	req.Header.Set("Apns-Expiration", strconv.FormatInt(time.Now().Add(pushExpiry).Unix(), 10))
	// The same one sent twice shows once.
	req.Header.Set("Apns-Collapse-Id", strconv.FormatInt(msg.ID, 10))
	status, b, err := s.pushDo(req)
	if err != nil {
		return false, true, err
	}
	if status == http.StatusOK {
		return false, false, nil
	}
	var e struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(b, &e)
	// A token of the wrong environment is a bad one too; the app registers again when it opens.
	return status == http.StatusGone || e.Reason == "BadDeviceToken", busy(status), fmt.Errorf("apns answered %d %s", status, e.Reason)
}

func (s *Service) sendFCM(ctx context.Context, d device, msg pushMessage) (gone, again bool, err error) {
	f := s.Cfg.FCM
	if f == nil {
		return false, false, nil
	}
	tok, err := s.fcmToken(ctx)
	if err != nil {
		return false, true, err
	}
	body, _ := json.Marshal(map[string]any{"message": map[string]any{
		"token": d.token, "data": msg.data(),
		"notification": map[string]string{"title": msg.Title, "body": msg.Body},
		"android": map[string]any{"priority": "HIGH", "ttl": fmt.Sprintf("%ds", int(pushExpiry.Seconds())),
			"notification": map[string]string{"tag": strconv.FormatInt(msg.ID, 10)}},
	}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://fcm.googleapis.com/v1/projects/"+url.PathEscape(f.ProjectID)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return false, false, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	status, b, err := s.pushDo(req)
	if err != nil {
		return false, true, err
	}
	if status == http.StatusOK {
		return false, false, nil
	}
	var e struct {
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &e)
	code := ""
	for _, d := range e.Error.Details {
		code += d.Code
	}
	return code == "UNREGISTERED", busy(status), fmt.Errorf("fcm answered %d %s", status, code)
}

// ---- the services' tokens ----

// pushTokens are the tokens this server signs in to the push services with, kept while they last.
type pushTokens struct {
	mu                  sync.Mutex
	apns, fcm           string
	apnsUntil, fcmUntil time.Time
}

// jwt signs a token; sign gets the SHA-256 of what is signed.
func jwt(header, claims map[string]any, sign func(sum []byte) ([]byte, error)) (string, error) {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding
	text := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	sum := sha256.Sum256([]byte(text))
	sig, err := sign(sum[:])
	return text + "." + enc.EncodeToString(sig), err
}

// apnsToken is reused for 50 minutes: Apple refuses one older than an hour, and new ones too often.
func (s *Service) apnsToken() (string, error) {
	t := &s.pushTokens
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Now().Before(t.apnsUntil) {
		return t.apns, nil
	}
	a := s.Cfg.APNS
	tok, err := jwt(map[string]any{"alg": "ES256", "kid": a.KeyID}, map[string]any{"iss": a.TeamID, "iat": time.Now().Unix()}, func(sum []byte) ([]byte, error) {
		r, v, err := ecdsa.Sign(rand.Reader, a.Key, sum)
		if err != nil {
			return nil, err
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		v.FillBytes(sig[32:])
		return sig, nil
	})
	if err == nil {
		t.apns, t.apnsUntil = tok, time.Now().Add(50*time.Minute)
	}
	return tok, err
}

const googleTokenURL = "https://oauth2.googleapis.com/token"

func (s *Service) fcmToken(ctx context.Context) (string, error) {
	t := &s.pushTokens
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Now().Before(t.fcmUntil) {
		return t.fcm, nil
	}
	f, now := s.Cfg.FCM, time.Now()
	assertion, err := jwt(map[string]any{"alg": "RS256", "typ": "JWT", "kid": f.KeyID}, map[string]any{"iss": f.Email, "aud": googleTokenURL,
		"scope": "https://www.googleapis.com/auth/firebase.messaging", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()},
		func(sum []byte) ([]byte, error) { return rsa.SignPKCS1v15(nil, f.Key, crypto.SHA256, sum) })
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, b, err := s.pushDo(req)
	if err != nil {
		return "", err
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if json.Unmarshal(b, &out) != nil || status != http.StatusOK || out.AccessToken == "" {
		return "", fmt.Errorf("the service account was refused (%d)", status)
	}
	t.fcm, t.fcmUntil = out.AccessToken, now.Add(time.Duration(out.ExpiresIn)*time.Second-5*time.Minute)
	return t.fcm, nil
}
