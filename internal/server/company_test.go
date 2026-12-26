package server_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// domain adds an email domain to a workspace and proves it.
func (f *fixture) domain(host, domain, joining string) {
	f.t.Helper()
	code, out := f.do("POST", host+"/api/tools/set_domain", map[string]string{"domain": domain, "joining": joining}, nil)
	if code != 200 {
		f.t.Fatalf("set_domain: %d %v", code, out)
	}
	ds := out["domains"].([]any)
	d := ds[len(ds)-1].(map[string]any)
	f.svc.LookupTXT = func(context.Context, string) ([]string, error) { return []string{d["record_value"].(string)}, nil }
	if code, out := f.do("POST", host+"/api/tools/verify_domain", map[string]string{"domain": domain}, nil); code != 200 {
		f.t.Fatalf("verify_domain: %d %v", code, out)
	}
}

// provider is a company's OpenID Connect provider. claims changes the next ID token's; sign its key.
type provider struct {
	*httptest.Server
	t         *testing.T
	key, sign *rsa.PrivateKey
	claims    map[string]any
	challenge string
	profile   map[string]any
}

func newProvider(t *testing.T) *provider {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &provider{t: t, key: k, sign: k, claims: map[string]any{}}
	enc := base64.RawURLEncoding.EncodeToString
	var nonce string
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys", "userinfo_endpoint": p.URL + "/me"})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != "app" || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" {
			t.Errorf("authorize: %v", q)
		}
		p.challenge, nonce = q.Get("code_challenge"), q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"c0de"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if id != "app" || secret != "s3cret" || r.FormValue("code") != "c0de" || enc(sum[:]) != p.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		c := map[string]any{"iss": p.URL, "sub": "u1", "aud": "app", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": nonce,
			"email": "ana@acme.test", "email_verified": true, "name": "Ana"}
		maps.Copy(c, p.claims)
		head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k"})
		body, _ := json.Marshal(c)
		text := enc(head) + "." + enc(body)
		h := sha256.Sum256([]byte(text))
		sig, _ := rsa.SignPKCS1v15(nil, p.sign, crypto.SHA256, h[:])
		answer(w, map[string]string{"id_token": text + "." + enc(sig), "access_token": "at"})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k", "n": enc(k.N.Bytes()), "e": enc(big.NewInt(int64(k.E)).Bytes())}}})
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			http.Error(w, "no", 401)
			return
		}
		answer(w, p.profile)
	})
	p.Server = httptest.NewTLSServer(mux)
	t.Cleanup(p.Close)
	return p
}

// browser is a fresh one, signed in nowhere.
func (f *fixture) browser() { f.client.Jar, _ = cookiejar.New(nil) }

// signInWith walks a fresh browser through the provider and returns where it ends up.
func (f *fixture) signInWith(p *provider, host, next string) string {
	f.t.Helper()
	f.browser()
	_, out := f.do("GET", host+"/auth/company?next="+url.QueryEscape(next), nil, nil)
	to, _ := out["_location"].(string)
	if !strings.HasPrefix(to, p.URL) {
		return to
	}
	c := p.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Get(to)
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	_, out = f.do("GET", resp.Header.Get("Location"), nil, nil)
	end, _ := out["_location"].(string)
	return end
}

func (f *fixture) me(host string) (email string) {
	_, out := f.do("GET", host+"/api/me", nil, nil)
	m, _ := out["member"].(map[string]any)
	email, _ = m["email"].(string)
	return email
}

func TestCompanySignIn(t *testing.T) {
	f := setup(t)
	p := newProvider(t)
	f.svc.OutboundHTTP = p.Client()
	acme := f.signup("acme")
	admin := f.client.Jar
	tool := func(name string, in map[string]any) (int, map[string]any) {
		f.client.Jar = admin
		return f.do("POST", acme+"/api/tools/"+name, in, nil)
	}
	must := func(name string, in map[string]any) map[string]any {
		t.Helper()
		code, out := tool(name, in)
		if code != 200 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		return out
	}
	set := map[string]any{"issuer": p.URL, "client_id": "app", "client_secret": "s3cret"}
	if code, _ := tool("set_company_sign_in", map[string]any{"issuer": p.URL + "/", "client_id": "app", "client_secret": "x"}); code != 400 {
		t.Errorf("an issuer that isn't exactly the provider's: %d", code)
	}
	if out := must("set_company_sign_in", set); strings.Contains(strings.Join(keysOf(out), " "), "secret") {
		t.Errorf("the secret comes back: %v", out)
	}
	// Without a proven domain the provider vouches for nobody.
	if to := f.signInWith(p, acme, "/"); to != "/login?error=denied" || f.me(acme) != "" {
		t.Errorf("no domain: %s", to)
	}
	f.client.Jar = admin
	f.domain(acme, "acme.test", "open")
	if code, _ := tool("require_company_sign_in", map[string]any{"required": true}); code != 400 {
		t.Errorf("required before it ever worked: %d", code)
	}

	for name, c := range map[string]struct {
		claims map[string]any
		forged bool
	}{
		"forged":           {forged: true},
		"expired":          {claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
		"wrong audience":   {claims: map[string]any{"aud": "another-app"}},
		"wrong issuer":     {claims: map[string]any{"iss": "https://evil.test"}},
		"another nonce":    {claims: map[string]any{"nonce": "x"}},
		"unverified email": {claims: map[string]any{"email_verified": false}},
		"unsaid":           {claims: map[string]any{"email_verified": nil}},
		"another domain":   {claims: map[string]any{"email": "ana@globex.test"}},
	} {
		p.claims, p.sign = c.claims, p.key
		if c.forged {
			p.sign, _ = rsa.GenerateKey(rand.Reader, 2048)
		}
		if to := f.signInWith(p, acme, "/"); !strings.HasPrefix(to, "/login?error=") || f.me(acme) != "" {
			t.Errorf("%s: got in, to %s", name, to)
		}
	}
	p.claims, p.sign = map[string]any{}, p.key
	if out := must("list_members", map[string]any{}); len(out["members"].([]any)) != 1 {
		t.Fatalf("a refused sign-in added someone: %v", out)
	}

	if to := f.signInWith(p, acme, "/team"); to != "/team" || f.me(acme) != "ana@acme.test" {
		t.Fatalf("signing in: %s as %q", to, f.me(acme))
	}
	ana := f.client.Jar
	// Somewhere else afterwards is not a place on this site.
	if to := f.signInWith(p, acme, "//evil.test"); to != "/" {
		t.Errorf("next: %s", to)
	}
	// The address may come from the profile instead, if it's the same person's.
	p.claims = map[string]any{"email": ""}
	p.profile = map[string]any{"sub": "u1", "email": "bo@acme.test", "email_verified": "true", "name": "Bo"}
	if to := f.signInWith(p, acme, "/"); to != "/" || f.me(acme) != "bo@acme.test" {
		t.Errorf("from the profile: %s as %q", to, f.me(acme))
	}
	p.profile["sub"] = "u2"
	if to := f.signInWith(p, acme, "/"); to != "/login?error=company" {
		t.Errorf("someone else's profile: %s", to)
	}
	p.claims = map[string]any{}
	// A callback this browser didn't ask for (someone else's code) signs nobody in.
	f.browser()
	if _, out := f.do("GET", acme+"/auth/company/callback?code=c0de&state=x", nil, nil); out["_location"] != "/login?error=company" || f.me(acme) != "" {
		t.Errorf("forged callback: %v", out)
	}
	// Someone removed doesn't come back through the provider.
	members := must("list_members", map[string]any{})["members"].([]any)
	for _, m := range members {
		if m := m.(map[string]any); m["email"] == "bo@acme.test" {
			must("update_member", map[string]any{"id": m["id"], "remove": true})
		}
	}
	p.claims = map[string]any{"email": "bo@acme.test"}
	if to := f.signInWith(p, acme, "/"); to != "/login?error=denied" {
		t.Errorf("removed: %s", to)
	}
	p.claims = map[string]any{}

	// Required: members use it, whatever link they still hold; admins and guests keep email.
	link := func(email string) string {
		t.Helper()
		_, out := f.do("POST", acme+"/api/login", map[string]string{"email": email}, nil)
		l, _ := out["dev_link"].(string)
		return l
	}
	must("invite", map[string]any{"email": "cy@acme.test"})
	early := link("cy@acme.test")
	f.browser()
	f.do("POST", link("cy@acme.test"), nil, nil)
	cy := f.client.Jar
	if f.me(acme) != "cy@acme.test" {
		t.Fatal("cy isn't in")
	}
	task := must("create_tasks", map[string]any{"tasks": []map[string]any{{"title": "Shared"}}})["tasks"].([]any)[0].(map[string]any)["id"]
	must("share_task", map[string]any{"task": task, "email": "gil@out.test"})
	if out := must("require_company_sign_in", map[string]any{"required": true}); out["required"] != true {
		t.Fatalf("require: %v", out)
	}
	if f.client.Jar = cy; f.me(acme) != "" {
		t.Error("a session from an email link outlived the rule")
	}
	if f.client.Jar = ana; f.me(acme) != "ana@acme.test" {
		t.Error("a session from the company's sign-in ended")
	}
	f.browser()
	if link("ana@acme.test") != "" || link("new@acme.test") != "" {
		t.Error("a member still gets an email link")
	}
	if _, out := f.do("POST", early, nil, nil); out["_location"] != "/login?error=denied" || f.me(acme) != "" {
		t.Errorf("a link from before: %v", out)
	}
	if link("gil@out.test") == "" {
		t.Error("a guest can't sign in")
	}
	f.browser()
	if f.do("POST", link("admin@acme.test"), nil, nil); f.me(acme) != "admin@acme.test" {
		t.Error("the last admin is locked out")
	}
	if _, out := f.do("GET", acme+"/api/me", nil, nil); out["company_sign_in"] != true || out["company_required"] != true {
		t.Errorf("me: %v", out)
	}
	// What it relies on can't be pulled from under it.
	for name, in := range map[string]map[string]any{"set_company_sign_in": {"remove": true}, "set_domain": {"domain": "acme.test", "remove": true}} {
		if code, out := tool(name, in); code != 409 {
			t.Errorf("%s while required: %d %v", name, code, out)
		}
	}
	must("require_company_sign_in", map[string]any{"required": false})
	must("set_company_sign_in", map[string]any{"remove": true})
	if link("ana@acme.test") == "" {
		t.Error("email links didn't come back")
	}
}

func keysOf(m map[string]any) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Someone on a domain that needs an admin's yes opens their link, asks, and gets in once it's given.
func TestAskToJoinOverHTTP(t *testing.T) {
	f := setup(t)
	acme := f.signup("acme")
	f.domain(acme, "acme.test", "ask")
	admin := f.client.Jar
	enter := func() string {
		t.Helper()
		f.browser()
		_, out := f.do("POST", acme+"/api/login", map[string]string{"email": "bo@acme.test"}, nil)
		link, _ := out["dev_link"].(string)
		_, out = f.do("POST", link, nil, nil)
		to, _ := out["_location"].(string)
		return to
	}
	if to := enter(); to != "/login?error=asked" || f.me(acme) != "" {
		t.Fatalf("asking: %s", to)
	}
	f.client.Jar = admin
	_, out := f.do("POST", acme+"/api/tools/get_sign_in", map[string]any{}, nil)
	id := out["requests"].([]any)[0].(map[string]any)["id"]
	if code, out := f.do("POST", acme+"/api/tools/decide_join_request", map[string]any{"id": id, "approve": true}, nil); code != 200 {
		t.Fatalf("approve: %d %v", code, out)
	}
	if to := enter(); to != "/" || f.me(acme) != "bo@acme.test" {
		t.Errorf("approved: %s", to)
	}
}
