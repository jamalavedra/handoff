package core_test

import (
	"encoding/base64"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

func mailEnv(t *testing.T, slug string) (*env, *core.Principal, string) {
	t.Helper()
	e := setup(t)
	e.s.Cfg.Secret, e.s.Cfg.MailDomain, e.s.Cfg.MailSecret = []byte("test secret"), "in.test", "s"
	p := e.org(t, slug)
	out, err := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "on"})
	if err != nil || !strings.HasPrefix(out.Address, slug+"-") || !strings.HasSuffix(out.Address, "@in.test") {
		t.Fatalf("address: %+v %v", out, err)
	}
	return e, p, out.Address
}

func eml(head []string, body string) []byte {
	return []byte(strings.Join(head, "\r\n") + "\r\n\r\n" + strings.ReplaceAll(body, "\n", "\r\n"))
}

func TestMailBecomesTask(t *testing.T) {
	e, p, addr := mailEnv(t, "mail-co") // a dash in the workspace's address too
	png64 := base64.StdEncoding.EncodeToString([]byte(png))
	raw := eml([]string{"From: Admin <Admin@Mail-co.test>", "To: " + strings.ToUpper(addr), "Message-ID: <1@x>",
		"Subject: =?utf-8?q?Fwd:_FW:_Caf=C3=A9_lease?=", "MIME-Version: 1.0", `Content-Type: multipart/mixed; boundary="b1"`},
		`--b1
Content-Type: multipart/alternative; boundary="b2"

--b2
Content-Type: text/plain; charset=windows-1252
Content-Transfer-Encoding: quoted-printable

Rent is 900=80. ![x](https://evil.test/p.png)
--b2
Content-Type: text/html

<p>HTML version</p>
--b2--
--b1
Content-Type: image/png
Content-Disposition: attachment; filename="../../plan.png"
Content-Transfer-Encoding: base64

`+png64+`
--b1
Content-Type: application/octet-stream; name="run.exe"
Content-Transfer-Encoding: base64

TVqQAAMAAAAEAAAA//8AALg=
--b1
Content-Type: message/rfc822

From: ana@x.test
Subject: Original

Please sign by Friday
--b1--
`)
	var wg sync.WaitGroup
	ids := make([]string, 4)
	for i := range ids { // sent several times at once, as a provider may
		wg.Go(func() { ids[i], _ = e.s.ReceiveMail(e.ctx, raw, "") })
	}
	wg.Wait()
	if ids[0] == "" || slices.ContainsFunc(ids, func(id string) bool { return id != ids[0] }) {
		t.Fatalf("one mail, tasks %v", ids)
	}
	d, err := e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	b := d.Task.Body
	if d.Task.Title != "Café lease" || !strings.Contains(b, "Rent is 900€.") || strings.Contains(b, "HTML version") || strings.Contains(b, "![x](") ||
		!strings.Contains(b, "Please sign by Friday") || !strings.Contains(b, "Not attached") || !strings.Contains(b, "run.exe") {
		t.Fatalf("task: %q\n%s", d.Task.Title, b)
	}
	if fs := e.files(t, p, core.FileParent{Task: ids[0]}); len(fs) != 1 || fs[0].Name != "plan.png" || fs[0].ContentType != "image/png" {
		t.Fatalf("files: %+v", fs)
	}
	// It's theirs alone, like the project it's in.
	bob := e.person(t, p, "Bob")
	if _, err := e.s.GetTask(e.ctx, bob, core.TaskIDIn{ID: ids[0]}); !core.IsCode(err, core.ErrNotFound) {
		t.Fatalf("bob opened it: %v", err)
	}
	// Only HTML, no subject, no id, a long line.
	id, err := e.s.ReceiveMail(e.ctx, eml([]string{"From: admin@mail-co.test", "Content-Type: text/html"}, "<style>p{}</style><p>One &amp; two</p><p>three</p>"), addr)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ = e.s.GetTask(e.ctx, p, core.TaskIDIn{ID: id}); d.Task.Title != "Mail from admin@mail-co.test" || !strings.Contains(d.Task.Body, "One & two\n") || strings.Contains(d.Task.Body, "p{}") {
		t.Fatalf("html: %q %q", d.Task.Title, d.Task.Body)
	}
	if _, err = e.s.ReceiveMail(e.ctx, eml([]string{"From: admin@mail-co.test", "Subject: " + strings.Repeat("Привет ", 90)}, "\x00x"), addr); err != nil {
		t.Fatalf("a long subject and a zero byte: %v", err)
	}
}

func TestMailRefused(t *testing.T) {
	e, p, addr := mailEnv(t, "refuse")
	send := func(to string, head ...string) error {
		_, err := e.s.ReceiveMail(e.ctx, eml(append(head, "Subject: Hi"), "x"), to)
		return err
	}
	me := "From: admin@refuse.test"
	for name, err := range map[string]error{
		"stranger":           send(addr, "From: eve@evil.test"),
		"two senders":        send(addr, "From: admin@refuse.test, eve@evil.test"),
		"two From headers":   send(addr, me, "From: eve@evil.test"),
		"no sender":          send(addr),
		"forged":             send(addr, "Authentication-Results: mx.test; spf=pass; dmarc=fail", me),
		"wrong token":        send("refuse-aaaaaaaaaaaaaaaaaaaaaaaa@in.test", me),
		"other workspace":    send(strings.Replace(addr, "refuse-", "other-", 1), me),
		"other domain":       send(strings.Replace(addr, "in.test", "evil.test", 1), me),
		"no recipient":       send("", me),
		"not a mail message": func() error { _, err := e.s.ReceiveMail(e.ctx, []byte("junk"), addr); return err }(),
	} {
		// The same answer each time: it doesn't tell which addresses exist.
		if !core.IsCode(err, core.ErrForbidden) || err.Error() != "not accepted" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Trusting a sender, or a whole domain, lets them in, and nobody whose domain only ends the same.
	for _, bad := range []string{"nope", "a b@x.test", "Ana <ana@x.test>"} {
		if _, err := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "trust", Trusted: []string{bad}}); !core.IsCode(err, core.ErrInvalid) {
			t.Errorf("trusted %q: %v", bad, err)
		}
	}
	if out, err := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "trust", Trusted: []string{" Ana@x.test", "@evil.test", "ana@x.test"}}); err != nil || !slices.Equal(out.Trusted, []string{"ana@x.test", "@evil.test"}) {
		t.Fatalf("trust: %+v %v", out, err)
	}
	if err := send(addr, "From: eve@evil.test"); err != nil {
		t.Fatalf("trusted domain: %v", err)
	}
	if err := send(addr, "From: eve@notevil.test"); err == nil {
		t.Fatal("a domain that only ends like a trusted one got in")
	}
	// Replaced, the old address stops working and the trusted stay. Off, both do.
	out, err := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "replace"})
	if err != nil || out.Address == addr || len(out.Trusted) != 2 {
		t.Fatalf("replace: %+v %v", out, err)
	}
	if err := send(addr, me); err == nil {
		t.Fatal("the old address still works")
	}
	if err := send(out.Address, me, "Message-ID: <new@x>"); err != nil {
		t.Fatalf("the new address: %v", err)
	}
	if again, _ := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "on"}); again.Address != out.Address {
		t.Fatal("turning it on again changed the address")
	}
	// Not for agents; nobody sees another's; someone removed gets nothing more.
	if _, err := e.s.GetMailAddress(e.ctx, e.agent(t, p, "Bot", nil), struct{}{}); !core.IsCode(err, core.ErrForbidden) {
		t.Fatalf("agent: %v", err)
	}
	bob := e.person(t, p, "Bob")
	if o, err := e.s.GetMailAddress(e.ctx, bob, struct{}{}); err != nil || o.Address != "" {
		t.Fatalf("bob: %+v %v", o, err)
	}
	bobs, err := e.s.SetMailAddress(e.ctx, bob, core.SetMailAddressIn{Action: "on"})
	if err != nil {
		t.Fatal(err)
	}
	if err := send(bobs.Address, "From: "+bob.Member.Email); err != nil {
		t.Fatalf("bob's own mail: %v", err)
	}
	if err := send(bobs.Address, me); err == nil {
		t.Fatal("an admin wrote to bob's address")
	}
	if _, err := e.s.UpdateMember(e.ctx, p, core.UpdateMemberIn{ID: bob.Member.ID, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if err := send(bobs.Address, "From: "+bob.Member.Email, "Message-ID: <later@x>"); err == nil {
		t.Fatal("a removed person's address still works")
	}
	if _, err := e.s.SetMailAddress(e.ctx, p, core.SetMailAddressIn{Action: "off"}); err != nil {
		t.Fatal(err)
	}
	if err := send(out.Address, me, "Message-ID: <off@x>"); err == nil {
		t.Fatal("works while off")
	}
	e.s.Cfg.MailSecret = ""
	if o, err := e.s.GetMailAddress(e.ctx, p, struct{}{}); err != nil || o.Enabled {
		t.Fatalf("server without mail: %+v %v", o, err)
	}
}
