package core_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/auth"
	"github.com/joalavedra/handoff/internal/config"
	"github.com/joalavedra/handoff/internal/core"
)

// pushServices stands in for Apple's and Google's push services and checks what it's sent as they do.
type pushServices struct {
	t        *testing.T
	apple    *ecdsa.PublicKey
	google   *rsa.PublicKey
	mu       sync.Mutex
	sent     []sentPush
	signIns  int               // how often Google was asked for a token
	statuses map[string][]int  // by device token: the answers to give before 200
	reasons  map[string]string // what goes with them
}

type sentPush struct{ host, token, title, body, task, kind string }

func (f *pushServices) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	refuse := func(token string) (int, string, bool) {
		if s := f.statuses[token]; len(s) > 0 {
			f.statuses[token] = s[1:]
			return s[0], f.reasons[token], true
		}
		return 0, "", false
	}
	str := func(v any) string { s, _ := v.(string); return s }
	switch r.URL.Host {
	case "oauth2.googleapis.com":
		f.signIns++
		form, _ := http.NewRequest("POST", "/", strings.NewReader(string(b)))
		form.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		text, claims, sig := splitJWT(f.t, form.FormValue("assertion"))
		if err := rsa.VerifyPKCS1v15(f.google, crypto.SHA256, sum(text), sig); err != nil || claims["iss"] != "push@demo.test" {
			f.t.Errorf("service account assertion: %v %v", err, claims)
		}
		return answer(200, `{"access_token":"ya29.test","expires_in":3600}`)
	case "fcm.googleapis.com":
		if r.Header.Get("Authorization") != "Bearer ya29.test" || r.URL.Path != "/v1/projects/demo/messages:send" {
			f.t.Errorf("fcm request: %s %q", r.URL, r.Header.Get("Authorization"))
		}
		var in struct {
			Message struct {
				Token              string
				Data, Notification map[string]string
			}
		}
		_ = json.Unmarshal(b, &in)
		m := in.Message
		if status, reason, ok := refuse(m.Token); ok {
			return answer(status, `{"error":{"details":[{"errorCode":"`+reason+`"}]}}`)
		}
		f.sent = append(f.sent, sentPush{r.URL.Host, m.Token, m.Notification["title"], m.Notification["body"], m.Data["task"], m.Data["kind"]})
	default:
		text, claims, sig := splitJWT(f.t, strings.TrimPrefix(r.Header.Get("Authorization"), "bearer "))
		if len(sig) != 64 || !ecdsa.Verify(f.apple, sum(text), new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) || claims["iss"] != "TEAM" {
			f.t.Errorf("apns token: %v", claims)
		}
		if r.Header.Get("Apns-Topic") != "app.demo" || r.Header.Get("Apns-Push-Type") != "alert" {
			f.t.Errorf("apns headers: %v", r.Header)
		}
		token := strings.TrimPrefix(r.URL.Path, "/3/device/")
		if status, reason, ok := refuse(token); ok {
			return answer(status, `{"reason":"`+reason+`"}`)
		}
		var in map[string]any
		_ = json.Unmarshal(b, &in)
		alert, _ := in["aps"].(map[string]any)["alert"].(map[string]any)
		f.sent = append(f.sent, sentPush{r.URL.Host, token, str(alert["title"]), str(alert["body"]), str(in["task"]), str(in["kind"])})
	}
	return answer(200, "{}")
}

func sum(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

func splitJWT(t *testing.T, tok string) (text string, claims map[string]any, sig []byte) {
	i := strings.LastIndex(tok, ".")
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Errorf("not a JWT: %q", tok)
		return "", nil, nil
	}
	c, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(c, &claims)
	sig, _ = base64.RawURLEncoding.DecodeString(parts[2])
	return tok[:i], claims, sig
}

// take runs a delivery round and returns what went out in it.
func (f *pushServices) take(e *env) []sentPush {
	e.s.DeliverPush(e.ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

func pushEnv(t *testing.T) (*env, *pushServices) {
	t.Helper()
	e := setup(t)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	e.s.Cfg.APNS = &config.APNS{Key: ec, KeyID: "KEY", TeamID: "TEAM", Topic: "app.demo"}
	e.s.Cfg.FCM = &config.FCM{Key: rk, Email: "push@demo.test", ProjectID: "demo"}
	f := &pushServices{t: t, apple: &ec.PublicKey, google: &rk.PublicKey, statuses: map[string][]int{}, reasons: map[string]string{}}
	e.s.OutboundHTTP = &http.Client{Transport: f}
	return e, f
}

func (e *env) device(t *testing.T, p *core.Principal, platform, token, environment string) {
	t.Helper()
	e.signedIn(t, p)
	if out, err := e.s.RegisterDevice(e.ctx, p, core.RegisterDeviceIn{Platform: platform, Token: token, Environment: environment}); err != nil || !out.Registered {
		t.Fatal(out, err)
	}
}

// signedIn gives p a session, as an email link does, and returns its token.
func (e *env) signedIn(t *testing.T, p *core.Principal) string {
	t.Helper()
	tok, err := (&auth.Store{DB: e.s.DB}).CreateSession(e.ctx, p.Org.ID, p.Member.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Session = auth.Hash(tok)
	return tok
}

func (e *env) devices(t *testing.T, p *core.Principal) int {
	t.Helper()
	set, err := e.s.GetNotificationSettings(e.ctx, p, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	return set.Devices
}

var iphone, pixel = strings.Repeat("ab12", 16), "fcm-token:" + strings.Repeat("x", 30)

func TestPushReachesEveryPhoneOnce(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	e.device(t, ana, "ios", iphone, "development")
	e.device(t, ana, "android", pixel, "")
	task := e.create(t, joan, core.NewTask{Title: "Send the deck", Assignee: "Ana"})[0]
	got := f.take(e)
	if len(got) != 2 {
		t.Fatalf("sent %+v", got)
	}
	for _, p := range got {
		if p.title != "Admin acme gave you a task" || p.body != "Send the deck" || p.task != task.ID || p.kind != "assigned" {
			t.Errorf("push: %+v", p)
		}
		if p.token == iphone && p.host != "api.sandbox.push.apple.com" {
			t.Errorf("a development app's push went to %s", p.host)
		}
	}
	if again := f.take(e); len(again) != 0 {
		t.Errorf("sent twice: %+v", again)
	}
	e.say(t, joan, core.CommentIn{ID: task.ID, Body: "@Ana is it ready?"})
	if got = f.take(e); len(got) != 2 || got[0].kind != "mention" || got[0].body != "Send the deck\n@Ana is it ready?" {
		t.Errorf("mention: %+v", got)
	}
	if f.signIns != 1 {
		t.Errorf("signed in to Google %d times", f.signIns)
	}
	// What Ana does herself, and what isn't meant for her, stays quiet.
	e.say(t, ana, core.CommentIn{ID: task.ID, Body: "Almost"})
	e.create(t, joan, core.NewTask{Title: "Mine"})
	if got = f.take(e); len(got) != 0 {
		t.Errorf("not for her: %+v", got)
	}
}

func TestPushHeldBack(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	e.device(t, ana, "ios", iphone, "")
	task := e.create(t, joan, core.NewTask{Title: "Deck"})[0]
	mention := func() []sentPush {
		t.Helper()
		e.say(t, joan, core.CommentIn{ID: task.ID, Body: "@Ana look"})
		return f.take(e)
	}
	settings := func(in core.SetNotificationSettingsIn) {
		t.Helper()
		if _, err := e.s.SetNotificationSettings(e.ctx, ana, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.s.WatchTask(e.ctx, ana, core.WatchTaskIn{ID: task.ID}); err != nil {
		t.Fatal(err)
	}
	if got := mention(); len(got) != 0 {
		t.Errorf("sent while she has the task open: %+v", got)
	}
	if _, err := e.s.WatchTask(e.ctx, ana, core.WatchTaskIn{ID: task.ID, Leave: true}); err != nil {
		t.Fatal(err)
	}
	if got := mention(); len(got) != 1 {
		t.Errorf("after leaving it: %+v", got)
	}
	settings(core.SetNotificationSettingsIn{Push: map[string]bool{"mention": false}})
	if got := mention(); len(got) != 0 {
		t.Errorf("a kind she turned off: %+v", got)
	}
	settings(core.SetNotificationSettingsIn{Push: map[string]bool{"mention": true}})
	// Quiet hours are in her own timezone, far from the server's.
	if _, err := e.s.SetTimezone(e.ctx, ana, core.SetTimezoneIn{Timezone: "Asia/Tokyo"}); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Tokyo")
	now := time.Now().In(loc)
	at := func(h int) *string { return ptr(now.Add(time.Duration(h) * time.Hour).Format("15:04")) }
	settings(core.SetNotificationSettingsIn{QuietFrom: at(-2), QuietTo: at(2)})
	if got := mention(); len(got) != 0 {
		t.Errorf("in her quiet hours: %+v", got)
	}
	settings(core.SetNotificationSettingsIn{QuietFrom: at(2), QuietTo: at(-2)})
	if got := mention(); len(got) != 1 {
		t.Errorf("outside her quiet hours: %+v", got)
	}
	// Read on another screen before it went out.
	e.say(t, joan, core.CommentIn{ID: task.ID, Body: "@Ana again"})
	if _, err := e.s.MarkRead(e.ctx, ana, core.MarkReadIn{All: true}); err != nil {
		t.Fatal(err)
	}
	if got := f.take(e); len(got) != 0 {
		t.Errorf("already read: %+v", got)
	}
	for _, in := range []core.SetNotificationSettingsIn{{Push: map[string]bool{"everything": true}}, {QuietFrom: ptr("25:00"), QuietTo: ptr("08:00")},
		{QuietFrom: ptr(""), QuietTo: ptr("08:00")}, {QuietFrom: ptr("08:00"), QuietTo: ptr("08:00")}} {
		if _, err := e.s.SetNotificationSettings(e.ctx, ana, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func TestPushFollowsAccess(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	e.device(t, ana, "ios", iphone, "")
	secret := e.create(t, joan, core.NewTask{Title: "Secret", Project: e.project(t, joan, "Board", "private")})[0]
	e.say(t, joan, core.CommentIn{ID: secret.ID, Body: "@Ana can't see this"})
	if got := f.take(e); len(got) != 0 {
		t.Errorf("a task she can't open: %+v", got)
	}
	task := e.create(t, joan, core.NewTask{Title: "Shared"})[0]
	gil := e.guest(t, joan, task.ID, "gil@out.test")
	e.device(t, gil, "android", pixel, "")
	e.say(t, joan, core.CommentIn{ID: secret.ID, Body: "@gil secret"})
	if got := f.take(e); len(got) != 0 {
		t.Errorf("a guest heard about another task: %+v", got)
	}
	e.say(t, joan, core.CommentIn{ID: task.ID, Body: "@gil hello"})
	if got := f.take(e); len(got) != 1 || got[0].token != pixel || got[0].task != task.ID {
		t.Errorf("a guest's mention: %+v", got)
	}
	// Someone removed gets nothing, and nothing on that phone if they come back.
	e.say(t, joan, core.CommentIn{ID: task.ID, Body: "@Ana bye"})
	if _, err := e.s.UpdateMember(e.ctx, joan, core.UpdateMemberIn{ID: ana.Member.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if got := f.take(e); len(got) != 0 {
		t.Errorf("after leaving: %+v", got)
	}
	if n := e.devices(t, e.person(t, joan, "Ana")); n != 0 {
		t.Errorf("%d phones came back with her", n)
	}
}

func TestPushTokens(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	ana, bo := e.person(t, joan, "Ana"), e.person(t, joan, "Bo")
	other := strings.Repeat("cd34", 16)
	e.device(t, ana, "ios", iphone, "")
	e.device(t, ana, "ios", other, "")
	e.device(t, ana, "android", pixel, "")
	f.statuses[iphone], f.reasons[iphone] = []int{410}, "Unregistered"
	f.statuses[pixel], f.reasons[pixel] = []int{404}, "UNREGISTERED"
	f.statuses[other], f.reasons[other] = []int{503}, "ServiceUnavailable"
	e.create(t, joan, core.NewTask{Title: "One", Assignee: "Ana"})
	if got := f.take(e); len(got) != 1 || got[0].token != other {
		t.Errorf("only the live phone, on the second try: %+v", got)
	}
	if n := e.devices(t, ana); n != 1 {
		t.Errorf("%d phones left, want the live one", n)
	}
	// A wrong server key says nothing about the phone.
	f.statuses[other], f.reasons[other] = []int{403}, "InvalidProviderToken"
	e.create(t, joan, core.NewTask{Title: "Two", Assignee: "Ana"})
	if f.take(e); e.devices(t, ana) != 1 {
		t.Error("dropped a phone over the server's own key")
	}
	// Nobody can take someone else's phone off, but signing in on it moves it.
	if _, err := e.s.UnregisterDevice(e.ctx, bo, core.UnregisterDeviceIn{Token: other}); err != nil || e.devices(t, ana) != 1 {
		t.Errorf("Bo removed Ana's phone: %v", err)
	}
	e.device(t, bo, "ios", other, "")
	if e.devices(t, ana) != 0 || e.devices(t, bo) != 1 {
		t.Error("the phone didn't move to who signed in on it")
	}
	if _, err := e.s.UnregisterDevice(e.ctx, bo, core.UnregisterDeviceIn{Token: other}); err != nil || e.devices(t, bo) != 0 {
		t.Errorf("unregister: %v", err)
	}
	for _, in := range []core.RegisterDeviceIn{{}, {Platform: "ios"}, {Platform: "ios", Token: "../../x"}, {Platform: "ios", Token: iphone, Environment: "test"},
		{Platform: "android", Token: "a b"}, {Platform: "web", Token: iphone}} {
		if _, err := e.s.RegisterDevice(e.ctx, bo, in); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	// Another workspace's phones are its own.
	globex := e.org(t, "globex")
	e.device(t, ana, "ios", iphone, "")
	if e.devices(t, globex) != 0 {
		t.Error("another workspace sees the phone")
	}
}

func TestPushOffWithoutSettings(t *testing.T) {
	e := setup(t)
	joan := e.org(t, "acme")
	ana := e.person(t, joan, "Ana")
	e.device(t, ana, "ios", iphone, "")
	e.create(t, joan, core.NewTask{Title: "Quiet", Assignee: "Ana"})
	set, err := e.s.GetNotificationSettings(e.ctx, ana, struct{}{})
	if err != nil || set.Available || !set.Push["mention"] {
		t.Fatalf("%+v %v", set, err)
	}
	e.s.RunPush(e.ctx) // returns at once: there is nothing to send with
	in, err := e.s.Inbox(e.ctx, ana, core.InboxIn{})
	if err != nil || in.Unread != 1 {
		t.Fatalf("inbox: %+v %v", in, err)
	}
}

func TestPushNeedsYourInput(t *testing.T) {
	e, f := pushEnv(t)
	joan := e.org(t, "acme")
	bot := e.agent(t, joan, "Bot", nil)
	e.device(t, joan, "ios", iphone, "")
	task := e.create(t, joan, core.NewTask{Title: "Book a table", Assignee: "Bot"})[0]
	e.say(t, bot, core.CommentIn{ID: task.ID, Body: "Found two places. Friday or Saturday?"})
	if err := core.HandBack(e.s, bot, task.ID, joan.Member); err != nil {
		t.Fatal(err)
	}
	if got := f.take(e); len(got) != 1 || got[0].kind != "input" || got[0].title != "Bot needs your input" || !strings.HasSuffix(got[0].body, "Friday or Saturday?") {
		t.Errorf("%+v", got)
	}
	// Deleting needs approval by default.
	if _, err := e.s.Trash(e.ctx, bot, core.TrashIn{ID: task.ID}); err != nil {
		t.Fatal(err)
	}
	if got := f.take(e); len(got) != 1 || got[0].kind != "approval" {
		t.Errorf("%+v", got)
	}
}
