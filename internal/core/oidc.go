package core

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/joalavedra/handoff/internal/auth"
)

// Signing in with the company's own provider: OpenID Connect's code flow with PKCE. What the flow has to
// remember between leaving and coming back travels in a sealed cookie. The provider is trusted only for
// addresses on domains the workspace has proven, and only ones it says are verified.

type oidcProvider struct {
	Issuer      string   `json:"issuer"`
	AuthURL     string   `json:"authorization_endpoint"`
	TokenURL    string   `json:"token_endpoint"`
	KeysURL     string   `json:"jwks_uri"`
	UserInfoURL string   `json:"userinfo_endpoint"`
	AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
}

// companyFlow is one sign-in on its way through the provider.
type companyFlow struct {
	State, Nonce, Verifier, Next string
	Issuer, ClientID             string
	Until                        int64
}

const companyFlowTTL = 10 * time.Minute

func (s *Service) companyRedirect(org *Org) string { return s.OrgURL(org) + "/auth/company/callback" }

type SetCompanySignInIn struct {
	Issuer       string `json:"issuer,omitempty" jsonschema:"the provider's issuer URL, e.g. https://login.acme.com"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty" jsonschema:"empty keeps the saved one, for the same issuer"`
	Remove       bool   `json:"remove,omitempty"`
}

// SetCompanySignIn connects the company's OpenID Connect provider, or removes it.
func (s *Service) SetCompanySignIn(ctx context.Context, p *Principal, in SetCompanySignInIn) (SignInOut, error) {
	issuer, id, secret := strings.TrimSpace(in.Issuer), strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	if !in.Remove && p.IsAdmin() {
		if id == "" || len(id) > 500 {
			return SignInOut{}, errf(ErrInvalid, "client_id is required")
		}
		// A provider that can't be read now wouldn't sign anyone in.
		if _, err := s.discover(ctx, issuer); err != nil {
			slog.Info("company sign-in: discovery", "org", p.Org.Slug, "err", err)
			return SignInOut{}, errf(ErrInvalid, "couldn't read the provider at %s: %s", issuer, clip(err.Error(), 200))
		}
	}
	return s.runSignIn(ctx, p, func(c *call) error {
		var was, wasID string
		var sealed []byte
		var required bool
		err := c.tx.QueryRow(c.ctx, `SELECT issuer, client_id, secret, required FROM company_sign_in`).Scan(&was, &wasID, &sealed, &required)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if required && (in.Remove || was != issuer || wasID != id) {
			return errf(ErrConflict, "company sign-in is required; stop requiring it before you change the provider")
		}
		if in.Remove {
			if _, err := c.tx.Exec(c.ctx, `DELETE FROM company_sign_in`); err != nil {
				return err
			}
			return c.event("", "sign_in_changed", map[string]any{"provider_removed": was})
		}
		switch {
		case secret != "":
			if sealed, err = s.seal([]byte(secret)); err != nil {
				return err
			}
		case sealed == nil || was != issuer:
			return errf(ErrInvalid, "enter the client secret from %s", issuer)
		}
		if _, err := c.tx.Exec(c.ctx, `INSERT INTO company_sign_in AS o (org_id, issuer, client_id, secret) VALUES ($1, $2, $3, $4)
			ON CONFLICT (org_id) DO UPDATE SET issuer = $2, client_id = $3, secret = $4, updated_at = now(),
				worked_at = CASE WHEN o.issuer = $2 AND o.client_id = $3 THEN o.worked_at END`, p.Org.ID, issuer, id, sealed); err != nil {
			return err
		}
		return c.event("", "sign_in_changed", map[string]any{"provider": issuer})
	})
}

// StartCompanySignIn is where to send the browser, and the flow to keep in its cookie.
func (s *Service) StartCompanySignIn(ctx context.Context, org *Org, next string) (to, flow string, err error) {
	issuer, id, _, err := s.companyProvider(ctx, org)
	if err != nil {
		return "", "", err
	}
	prov, err := s.discover(ctx, issuer)
	if err != nil {
		return "", "", err
	}
	f := companyFlow{State: auth.NewToken(""), Nonce: auth.NewToken(""), Verifier: auth.NewToken(""), Next: next,
		Issuer: issuer, ClientID: id, Until: time.Now().Add(companyFlowTTL).Unix()}
	b, _ := json.Marshal(f)
	sealed, err := s.seal(append([]byte("company:"+org.ID+":"), b...))
	if err != nil {
		return "", "", err
	}
	challenge := sha256.Sum256([]byte(f.Verifier))
	u, err := url.Parse(prov.AuthURL)
	if err != nil {
		return "", "", err
	}
	q := u.Query()
	for k, v := range map[string]string{"response_type": "code", "client_id": id, "redirect_uri": s.companyRedirect(org), "scope": "openid email profile",
		"state": f.State, "nonce": f.Nonce, "code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256"} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), base64.RawURLEncoding.EncodeToString(sealed), nil
}

// FinishCompanySignIn trades the provider's code for who signed in, and lets them in.
func (s *Service) FinishCompanySignIn(ctx context.Context, org *Org, flow, state, code string) (m *Member, next string, err error) {
	sealed, err := base64.RawURLEncoding.DecodeString(flow)
	if err != nil {
		return nil, "", err
	}
	plain, err := s.unseal(sealed)
	if err != nil {
		return nil, "", err
	}
	var f companyFlow
	raw, ok := strings.CutPrefix(string(plain), "company:"+org.ID+":")
	if !ok || json.Unmarshal([]byte(raw), &f) != nil || f.State == "" || f.State != state || code == "" || time.Now().Unix() > f.Until {
		return nil, "", errors.New("not the sign-in this browser started, or it took too long")
	}
	issuer, id, secret, err := s.companyProvider(ctx, org)
	if err != nil {
		return nil, "", err
	}
	if issuer != f.Issuer || id != f.ClientID {
		return nil, "", errors.New("the provider changed meanwhile")
	}
	prov, err := s.discover(ctx, issuer)
	if err != nil {
		return nil, "", err
	}
	who, err := s.companyUser(ctx, prov, org, id, secret, code, f)
	if err != nil {
		return nil, "", err
	}
	email := strings.ToLower(strings.TrimSpace(who.Email))
	err = s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		joining, err := domainJoining(ctx, tx, email)
		if err != nil {
			return err
		}
		if joining == "" {
			return errf(ErrForbidden, "%s isn't on this company's email domain", email)
		}
		_, err = tx.Exec(ctx, `UPDATE company_sign_in SET worked_at = now() WHERE issuer = $1 AND client_id = $2`, issuer, id)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	m, err = s.MemberForLogin(ctx, org, email, who.Name)
	return m, f.Next, err
}

func (s *Service) companyProvider(ctx context.Context, org *Org) (issuer, id, secret string, err error) {
	var sealed []byte
	err = s.DB.InOrg(ctx, org.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT issuer, client_id, secret FROM company_sign_in`).Scan(&issuer, &id, &sealed)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", errf(ErrNotFound, "company sign-in isn't set up here")
	}
	if err != nil {
		return "", "", "", err
	}
	b, err := s.unseal(sealed)
	return issuer, id, string(b), err
}

// oidcDo reads a small JSON document from the provider.
func (s *Service) oidcDo(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := s.outbound().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", req.URL.Host, resp.StatusCode)
	}
	return json.Unmarshal(b, out)
}

func (s *Service) oidcGet(ctx context.Context, addr, bearer string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return s.oidcDo(req, out)
}

// secureURL: passwords and codes go there, so it's https, except where the server may call its own network.
func (s *Service) secureURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http" && (s.Cfg.Dev || s.Cfg.SingleOrg != ""))
}

func (s *Service) discover(ctx context.Context, issuer string) (*oidcProvider, error) {
	if !s.secureURL(issuer) || strings.ContainsAny(issuer, "?#") {
		return nil, errors.New("the issuer must be an https URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var p oidcProvider
	if err := s.oidcGet(ctx, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", "", &p); err != nil {
		return nil, err
	}
	if p.Issuer != issuer {
		return nil, fmt.Errorf("it calls itself %q; use exactly that as the issuer", p.Issuer)
	}
	if !s.secureURL(p.AuthURL) || !s.secureURL(p.TokenURL) || !s.secureURL(p.KeysURL) {
		return nil, errors.New("it doesn't offer sign-in over https")
	}
	return &p, nil
}

type idClaims struct {
	Issuer   string    `json:"iss"`
	Subject  string    `json:"sub"`
	Audience oneOrMany `json:"aud"`
	Party    string    `json:"azp"`
	Expires  float64   `json:"exp"`
	Issued   float64   `json:"iat"`
	Nonce    string    `json:"nonce"`
	Email    string    `json:"email"`
	Verified looseBool `json:"email_verified"`
	Name     string    `json:"name"`
}

type oneOrMany []string

func (o *oneOrMany) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*o = []string{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(o))
}

// looseBool: some providers send "true".
type looseBool bool

func (l *looseBool) UnmarshalJSON(b []byte) error {
	*l = string(b) == "true" || string(b) == `"true"`
	return nil
}

// companyUser redeems the code and returns who the checked ID token says signed in.
func (s *Service) companyUser(ctx context.Context, prov *oidcProvider, org *Org, id, secret, code string, f companyFlow) (*idClaims, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.companyRedirect(org)}, "code_verifier": {f.Verifier}}
	basic := len(prov.AuthMethods) == 0 || slices.Contains(prov.AuthMethods, "client_secret_basic")
	if !basic {
		form.Set("client_id", id)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, prov.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(secret))
	}
	var tok struct {
		ID     string `json:"id_token"`
		Access string `json:"access_token"`
	}
	if err := s.oidcDo(req, &tok); err != nil {
		return nil, fmt.Errorf("exchange the code: %w", err)
	}
	var keys jwks
	if err := s.oidcGet(ctx, prov.KeysURL, "", &keys); err != nil {
		return nil, fmt.Errorf("read its keys: %w", err)
	}
	c, err := checkIDToken(tok.ID, keys, prov.Issuer, id, f.Nonce, time.Now())
	if err != nil {
		return nil, err
	}
	// With the code flow a provider may leave the address to its userinfo endpoint.
	if c.Email == "" && tok.Access != "" && s.secureURL(prov.UserInfoURL) {
		var u idClaims
		if err := s.oidcGet(ctx, prov.UserInfoURL, tok.Access, &u); err != nil {
			return nil, fmt.Errorf("read the profile: %w", err)
		}
		if u.Subject != c.Subject {
			return nil, errors.New("the profile is someone else's")
		}
		c.Email, c.Verified, c.Name = u.Email, u.Verified, u.Name
	}
	if c.Email == "" || !c.Verified {
		return nil, errors.New("the provider doesn't say the email address is verified")
	}
	return c, nil
}

type jwks struct {
	Keys []struct {
		Type  string `json:"kty"`
		ID    string `json:"kid"`
		Use   string `json:"use"`
		N, E  string
		Curve string `json:"crv"`
		X, Y  string
	} `json:"keys"`
}

// verify checks a signature with the provider's keys: RS256 or ES256, whatever the token says of itself.
func (k jwks) verify(alg, kid string, sum, sig []byte) bool {
	num := func(s string) *big.Int {
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil {
			return new(big.Int)
		}
		return new(big.Int).SetBytes(b)
	}
	for _, key := range k.Keys {
		if key.Use == "enc" || kid != "" && key.ID != "" && key.ID != kid {
			continue
		}
		switch {
		case alg == "RS256" && key.Type == "RSA":
			n, e := num(key.N), num(key.E)
			if n.BitLen() < 2048 || !e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31-1 {
				continue
			}
			if rsa.VerifyPKCS1v15(&rsa.PublicKey{N: n, E: int(e.Int64())}, crypto.SHA256, sum, sig) == nil {
				return true
			}
		case alg == "ES256" && key.Type == "EC" && key.Curve == "P-256" && len(sig) == 64:
			x, y := num(key.X), num(key.Y)
			if x.BitLen() > 256 || y.BitLen() > 256 {
				continue
			}
			point := append([]byte{4}, make([]byte, 64)...)
			x.FillBytes(point[1:33])
			y.FillBytes(point[33:])
			if pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point); err == nil && ecdsa.Verify(pub, sum, new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				return true
			}
		}
	}
	return false
}

// checkIDToken verifies an ID token as OpenID Connect Core 3.1.3.7 says.
func checkIDToken(raw string, keys jwks, issuer, client, nonce string, now time.Time) (*idClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("no ID token")
	}
	var head struct {
		Alg  string   `json:"alg"`
		Kid  string   `json:"kid"`
		Crit []string `json:"crit"`
	}
	h, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	body, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if errors.Join(err1, err2, err3) != nil || json.Unmarshal(h, &head) != nil || len(head.Crit) > 0 {
		return nil, errors.New("the ID token can't be read")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !keys.verify(head.Alg, head.Kid, sum[:], sig) {
		return nil, errors.New("the ID token isn't signed by the provider")
	}
	var c idClaims
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, errors.New("the ID token can't be read")
	}
	const skew = time.Minute
	switch {
	case c.Issuer != issuer:
		return nil, errors.New("the ID token is from another issuer")
	case !slices.Contains(c.Audience, client) || len(c.Audience) > 1 && c.Party == "" || c.Party != "" && c.Party != client:
		return nil, errors.New("the ID token is for another app")
	case now.Add(-skew).Unix() >= int64(c.Expires):
		return nil, errors.New("the ID token has expired")
	case c.Issued == 0 || int64(c.Issued) > now.Add(skew).Unix():
		return nil, errors.New("the ID token has no plausible date")
	case nonce == "" || c.Nonce != nonce:
		return nil, errors.New("the ID token is from another sign-in")
	case c.Subject == "":
		return nil, errors.New("the ID token names nobody")
	}
	return &c, nil
}
