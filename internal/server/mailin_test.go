package server_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"testing"
	"time"
)

func TestMailInbound(t *testing.T) {
	f := setup(t)
	acme := f.signup("acme")
	const in = "http://handoff.test/api/mail/inbound"
	if code, _ := f.do("POST", in, "x", nil); code != 404 {
		t.Fatalf("off: %d", code)
	}
	f.svc.Cfg.MailDomain, f.svc.Cfg.MailSecret = "in.test", "mail-secret"
	code, out := f.do("POST", acme+"/api/tools/set_mail_address", map[string]any{"action": "on"}, nil)
	if code != 200 {
		t.Fatalf("address: %d %v", code, out)
	}
	addr := out["address"].(string)
	sign := func(msg string) string {
		mac := hmac.New(sha256.New, []byte("mail-secret"))
		mac.Write([]byte(msg))
		return hex.EncodeToString(mac.Sum(nil))
	}
	post := func(at time.Time, signed, body string) (int, map[string]any) {
		ts := fmt.Sprint(at.Unix())
		return f.do("POST", in, body, map[string]string{"Content-Type": "message/rfc822", "X-Handoff-Signature": "t=" + ts + ",v1=" + sign(ts+"."+signed)})
	}
	msg := "From: admin@acme.test\r\nTo: " + addr + "\r\nMessage-ID: <1@x>\r\nSubject: Pay the rent\r\n\r\nby Friday"
	code, out = post(time.Now(), msg, msg)
	if code != 200 || out["task"] == "" {
		t.Fatalf("signed: %d %v", code, out)
	}
	if _, task := f.do("POST", acme+"/api/tools/get_task", map[string]any{"id": out["task"]}, nil); task["task"].(map[string]any)["title"] != "Pay the rent" {
		t.Fatalf("task: %v", task)
	}
	first := out["task"]
	if code, out = post(time.Now(), msg, msg); code != 200 || out["task"] != first {
		t.Fatalf("sent again: %d %v", code, out)
	}
	for name, c := range map[string]func() (int, map[string]any){
		"changed after signing": func() (int, map[string]any) { return post(time.Now(), msg, msg+"!") },
		"an hour old":           func() (int, map[string]any) { return post(time.Now().Add(-time.Hour), msg, msg) },
		"from the future":       func() (int, map[string]any) { return post(time.Now().Add(time.Hour), msg, msg) },
		"unsigned":              func() (int, map[string]any) { return f.do("POST", in, msg, nil) },
	} {
		if code, out := c(); code != 401 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	// 406 tells the provider not to send it again.
	stranger := "From: eve@evil.test\r\nTo: " + addr + "\r\n\r\nhi"
	if code, _ = post(time.Now(), stranger, stranger); code != 406 {
		t.Fatalf("stranger: %d", code)
	}

	// Mailgun's raw-message form, where the recipient may only be on the envelope.
	form := func(sig string) (int, map[string]any) {
		ts := fmt.Sprint(time.Now().Add(-2 * time.Hour).Unix())
		if sig == "" {
			sig = sign(ts + "tok")
		}
		v := url.Values{"timestamp": {ts}, "token": {"tok"}, "signature": {sig}, "recipient": {addr}, "body-mime": {"From: admin@acme.test\r\nTo: someone@else.test\r\nSubject: Forwarded\r\n\r\nx"}}
		return f.do("POST", in+"?as=mime", v.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	}
	if code, out = form(""); code != 200 || out["task"] == first {
		t.Fatalf("form: %d %v", code, out)
	}
	if code, _ = form(sign("other")); code != 401 {
		t.Fatalf("form, bad signature: %d", code)
	}
}
