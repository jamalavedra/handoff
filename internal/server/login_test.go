package server_test

import (
	"net/url"
	"regexp"
	"testing"
)

func TestUnsubscribeNeedsNoSession(t *testing.T) {
	f := setup(t)
	acme := f.signup("acme")
	var link string
	f.svc.SendMail = func(_, _, _ string, headers ...string) error {
		link = regexp.MustCompile(`<(\S+)>`).FindStringSubmatch(headers[0])[1]
		return nil
	}
	f.do("POST", acme+"/api/tools/invite", map[string]string{"email": "bo@acme.test"}, nil)
	if code, out := f.do("POST", acme+"/api/tools/set_notification_settings", map[string]any{"digest": true}, nil); code != 200 || out["digest"] != true {
		t.Fatalf("turn on: %d %v", code, out)
	}
	f.sendDigestNow()
	if link == "" {
		t.Fatal("no email")
	}
	jar := f.client.Jar
	f.client.Jar = nil
	if code, _ := f.do("GET", link, nil, nil); code != 200 {
		t.Fatalf("page: %d", code)
	}
	u, _ := url.Parse(link)
	if code, _ := f.do("POST", acme+"/unsubscribe?m="+u.Query().Get("m")+"&s=x", nil, map[string]string{"X-Handoff": ""}); code != 400 {
		t.Errorf("forged: %d", code)
	}
	// The way a mail app's button does it.
	if code, _ := f.do("POST", link, "List-Unsubscribe=One-Click", map[string]string{"X-Handoff": "", "Content-Type": "application/x-www-form-urlencoded"}); code != 200 {
		t.Errorf("one click: %d", code)
	}
	f.client.Jar = jar
	if _, out := f.do("POST", acme+"/api/tools/get_notification_settings", map[string]any{}, nil); out["digest"] != false {
		t.Errorf("still on: %v", out)
	}
}

// sendDigestNow makes the admin's daily email due, with something unread, and sends it.
func (f *fixture) sendDigestNow() {
	f.t.Helper()
	org, err := f.svc.OrgBySlug(f.t.Context(), "acme")
	if err != nil {
		f.t.Fatal(err)
	}
	f.inOrg(org.ID, `UPDATE notification_settings SET digest_at = now() - interval '2 days'`)
	f.inOrg(org.ID, `UPDATE members SET timezone = (SELECT name FROM pg_timezone_names WHERE name LIKE 'Etc/GMT%' AND extract(hour FROM now() AT TIME ZONE name) BETWEEN 9 AND 20 LIMIT 1)`)
	f.inOrg(org.ID, `INSERT INTO tasks (org_id, id, project_id, title, created_by) SELECT p.org_id, 't-1', p.id, 'Deck', m.id FROM projects p JOIN members m ON m.role = 'admin' LIMIT 1`)
	f.inOrg(org.ID, `INSERT INTO notifications (org_id, member_id, kind, task_id, actor_id) SELECT a.org_id, a.id, 'mention', 't-1', b.id FROM members a, members b WHERE a.role = 'admin' AND b.role <> 'admin' LIMIT 1`)
	f.svc.SendDigests(f.t.Context())
}
