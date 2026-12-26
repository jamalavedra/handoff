package core

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestCheckIDToken(t *testing.T) {
	enc := base64.RawURLEncoding.EncodeToString
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	point, _ := ek.PublicKey.Bytes()
	var keys jwks
	doc, _ := json.Marshal(map[string]any{"keys": []map[string]string{
		{"kty": "RSA", "kid": "r", "use": "sig", "n": enc(rk.N.Bytes()), "e": enc(big.NewInt(int64(rk.E)).Bytes())},
		{"kty": "EC", "kid": "e", "crv": "P-256", "x": enc(point[1:33]), "y": enc(point[33:])},
	}})
	if err := json.Unmarshal(doc, &keys); err != nil {
		t.Fatal(err)
	}
	rs := func(k *rsa.PrivateKey) func([]byte) ([]byte, error) {
		return func(sum []byte) ([]byte, error) { return rsa.SignPKCS1v15(nil, k, crypto.SHA256, sum) }
	}
	es := func(sum []byte) ([]byte, error) {
		r, s, err := ecdsa.Sign(rand.Reader, ek, sum)
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig, err
	}
	now := time.Now()
	good := map[string]any{"iss": "https://id.test", "sub": "1", "aud": "app", "exp": now.Add(time.Minute).Unix(), "iat": now.Unix(), "nonce": "n", "email": "ana@acme.test", "email_verified": true}
	rsHead, esHead := map[string]any{"alg": "RS256", "kid": "r"}, map[string]any{"alg": "ES256", "kid": "e"}
	with := func(kv ...any) map[string]any {
		c := maps.Clone(good)
		for i := 0; i < len(kv); i += 2 {
			if c[kv[i].(string)] = kv[i+1]; kv[i+1] == nil {
				delete(c, kv[i].(string))
			}
		}
		return c
	}
	for _, c := range []struct {
		name         string
		head, claims map[string]any
		sign         func([]byte) ([]byte, error)
		ok           bool
	}{
		{"rsa", rsHead, good, rs(rk), true},
		{"ecdsa", esHead, good, es, true},
		{"no kid", map[string]any{"alg": "RS256"}, good, rs(rk), true},
		{"several audiences", rsHead, with("aud", []string{"app", "x"}, "azp", "app"), rs(rk), true},
		{"forged", rsHead, good, rs(other), false},
		{"unknown key", map[string]any{"alg": "RS256", "kid": "z"}, good, rs(rk), false},
		{"unsigned", map[string]any{"alg": "none"}, good, func([]byte) ([]byte, error) { return nil, nil }, false},
		// The classic: the public key used as a shared secret.
		{"hmac", map[string]any{"alg": "HS256", "kid": "r"}, good, func(sum []byte) ([]byte, error) {
			m := hmac.New(sha256.New, rk.N.Bytes())
			m.Write(sum)
			return m.Sum(nil), nil
		}, false},
		{"the other key's algorithm", map[string]any{"alg": "ES256", "kid": "r"}, good, es, false},
		{"critical extension", map[string]any{"alg": "RS256", "kid": "r", "crit": []string{"x"}}, good, rs(rk), false},
		{"another issuer", rsHead, with("iss", "https://evil.test"), rs(rk), false},
		{"another app", rsHead, with("aud", "other"), rs(rk), false},
		{"no audience", rsHead, with("aud", nil), rs(rk), false},
		{"several audiences, unnamed party", rsHead, with("aud", []string{"app", "x"}), rs(rk), false},
		{"another party", rsHead, with("azp", "x"), rs(rk), false},
		{"expired", rsHead, with("exp", now.Add(-2*time.Minute).Unix()), rs(rk), false},
		{"no expiry", rsHead, with("exp", nil), rs(rk), false},
		{"from the future", rsHead, with("iat", now.Add(time.Hour).Unix()), rs(rk), false},
		{"another nonce", rsHead, with("nonce", "x"), rs(rk), false},
		{"no nonce", rsHead, with("nonce", nil), rs(rk), false},
		{"nobody", rsHead, with("sub", nil), rs(rk), false},
	} {
		tok, err := jwt(c.head, c.claims, c.sign)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checkIDToken(tok, keys, "https://id.test", "app", "n", now); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	tok, _ := jwt(rsHead, good, rs(rk))
	parts := strings.Split(tok, ".")
	body, _ := json.Marshal(with("email", "boss@acme.test"))
	for _, bad := range []string{"", "a.b", tok + ".x", parts[0] + "." + enc(body) + "." + parts[2], parts[0] + "." + parts[1] + "."} {
		if _, err := checkIDToken(bad, keys, "https://id.test", "app", "n", now); err == nil {
			t.Errorf("accepted %.20q…", bad)
		}
	}
}
