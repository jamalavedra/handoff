// Package config loads Handoff's runtime configuration from the environment.
package config

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

type Config struct {
	Addr        string
	DatabaseURL string
	// BaseURL is the public URL of the apex, e.g. https://handoff.app.
	// Orgs live at <slug>.<host>; its scheme and port are reused for org URLs.
	BaseURL *url.URL
	// SingleOrg, when set, serves exactly one org (self-hosted mode) on any host.
	SingleOrg     string
	SingleOrgName string
	AllowSignup   bool
	// Dev returns magic login links in API responses instead of only mailing them.
	Dev bool

	SMTPURL  string
	MailFrom string

	GoogleClientID     string
	GoogleClientSecret string

	// ComposioAPIKey turns on Settings → Apps: each person connects their own Gmail, Calendar… through
	// Composio, and their assistant can read them. ComposioURL is the API base (tests point it elsewhere).
	ComposioAPIKey string
	ComposioURL    string
	// ComposioXAuthConfig is the Composio auth config (made with your own X developer app) that X
	// needs: Composio has no shared one for it. Without it, X isn't offered.
	ComposioXAuthConfig string

	// MailDomain and MailSecret turn on mail to Handoff: people's addresses are at that domain, and the
	// provider that receives its mail signs what it posts to /api/mail/inbound with that secret.
	MailDomain string
	MailSecret string

	// Push notifications for the phone apps; each is off when nil.
	APNS *APNS
	FCM  *FCM

	Secret []byte
}

var slugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// ValidSlug reports whether s can be used as an org subdomain.
func ValidSlug(s string) bool { return slugRe.MatchString(s) }

func Load() (*Config, error) {
	c := &Config{
		Addr:                env("HANDOFF_ADDR", ":8080"),
		DatabaseURL:         os.Getenv("DATABASE_URL"),
		SingleOrg:           strings.ToLower(os.Getenv("HANDOFF_SINGLE_ORG")),
		SingleOrgName:       os.Getenv("HANDOFF_SINGLE_ORG_NAME"),
		Dev:                 truthy(os.Getenv("HANDOFF_DEV")),
		SMTPURL:             os.Getenv("HANDOFF_SMTP_URL"),
		MailFrom:            env("HANDOFF_MAIL_FROM", "Handoff <no-reply@localhost>"),
		GoogleClientID:      os.Getenv("HANDOFF_GOOGLE_CLIENT_ID"),
		GoogleClientSecret:  os.Getenv("HANDOFF_GOOGLE_CLIENT_SECRET"),
		ComposioAPIKey:      strings.TrimSpace(os.Getenv("HANDOFF_COMPOSIO_API_KEY")),
		ComposioURL:         env("HANDOFF_COMPOSIO_URL", "https://backend.composio.dev/api/v3.1"),
		ComposioXAuthConfig: strings.TrimSpace(os.Getenv("HANDOFF_COMPOSIO_X_AUTH_CONFIG")),
		MailDomain:          strings.ToLower(strings.TrimSpace(os.Getenv("HANDOFF_MAIL_DOMAIN"))),
		MailSecret:          strings.TrimSpace(os.Getenv("HANDOFF_MAIL_SECRET")),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if (c.MailDomain == "") != (c.MailSecret == "") {
		return nil, fmt.Errorf("HANDOFF_MAIL_DOMAIN and HANDOFF_MAIL_SECRET go together: set both or neither")
	}
	base, err := url.Parse(env("HANDOFF_BASE_URL", "http://handoff.localhost:8080"))
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("HANDOFF_BASE_URL must be an absolute http(s) URL")
	}
	base.Path, base.RawQuery, base.Fragment = "", "", ""
	c.BaseURL = base
	if c.SingleOrg != "" && !ValidSlug(c.SingleOrg) {
		return nil, fmt.Errorf("HANDOFF_SINGLE_ORG must be a lowercase slug")
	}
	if c.SingleOrgName == "" {
		c.SingleOrgName = c.SingleOrg
	}
	if c.APNS, err = loadAPNS(); err != nil {
		return nil, err
	}
	if c.FCM, err = loadFCM(); err != nil {
		return nil, err
	}
	c.AllowSignup = c.SingleOrg == ""
	if v, ok := os.LookupEnv("HANDOFF_ALLOW_SIGNUP"); ok {
		c.AllowSignup = truthy(v) && c.SingleOrg == ""
	}
	// The secret encrypts stored credentials and signs links, so it must survive restarts and be
	// the same on every process. Only dev mode may make one up.
	switch s := os.Getenv("HANDOFF_SECRET"); {
	case len(s) >= 32:
		c.Secret = []byte(s)
	case c.Dev && s == "":
		c.Secret = make([]byte, 32)
		_, _ = rand.Read(c.Secret)
	case c.Dev:
		c.Secret = []byte(s)
	default:
		return nil, fmt.Errorf("HANDOFF_SECRET must be set to 32 or more random characters, the same on every server and kept across restarts (generate one with: openssl rand -hex 32)")
	}
	return c, nil
}

// BaseHost is the apex hostname without port.
func (c *Config) BaseHost() string { return c.BaseURL.Hostname() }

// OrgURL is the canonical URL of an org's workspace.
func (c *Config) OrgURL(slug string) string {
	if c.SingleOrg != "" {
		return c.BaseURL.String()
	}
	host := slug + "." + c.BaseURL.Hostname()
	if p := c.BaseURL.Port(); p != "" {
		host += ":" + p
	}
	return c.BaseURL.Scheme + "://" + host
}

// URLForHost builds a URL on a host the request arrived on, keeping the public scheme.
func (c *Config) URLForHost(host string) string { return c.BaseURL.Scheme + "://" + host }

func (c *Config) Secure() bool { return c.BaseURL.Scheme == "https" }

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func truthy(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
