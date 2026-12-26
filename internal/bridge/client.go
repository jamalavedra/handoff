package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// client talks to a workspace. It trusts no address but the one the person paired with: it follows no
// redirects, which would carry the key along.
var client = &http.Client{
	Timeout:       60 * time.Second, // a poll takes 25
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// Names under localhost are this computer (RFC 6761), though not every resolver knows it.
			if host, port, err := net.SplitHostPort(addr); err == nil && strings.HasSuffix(host, ".localhost") {
				addr = net.JoinHostPort("127.0.0.1", port)
			}
			return (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}).DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     30 * time.Second,
	},
}

// apiError is the workspace refusing something, in its own words.
type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func send(req *http.Request, out any) error {
	req.Header.Set("X-Handoff", "1")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error string `json:"error"`
			Desc  string `json:"error_description"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Desc != "" {
			e.Error = e.Desc
		}
		if e.Error == "" {
			e.Error = fmt.Sprintf("%s answered %d", req.URL.Host, resp.StatusCode)
		}
		return &apiError{resp.StatusCode, e.Error}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s didn't answer like a Handoff workspace", req.URL.Host)
	}
	return nil
}

// call is one request as an agent.
func (a *Agent) call(ctx context.Context, method, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, a.URL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Key)
	req.Header.Set("Content-Type", "application/json")
	return send(req, out)
}

// workspaceURL is the address of a workspace, from what the person typed.
func workspaceURL(s string) (string, error) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q isn't an address; use your workspace's, like https://acme.example.com", s)
	}
	h := u.Hostname()
	if u.Scheme != "https" && !(u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1" || strings.HasSuffix(h, ".localhost"))) {
		return "", fmt.Errorf("use the https address of your workspace: a key sent over http can be read on the way")
	}
	return u.Scheme + "://" + u.Host, nil
}
