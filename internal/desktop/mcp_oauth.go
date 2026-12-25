package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// OAuth is opt-in for a known issuer and resource only. Neither an import nor
// a server challenge can supply a browser URL or a token destination.
const notionIssuer = "https://mcp.notion.com"
const notionResource = notionIssuer + "/mcp"

var errSignIn = errors.New("Notion sign-in failed or expired. Check browser consent and try again.")

type signInJob struct {
	token, id string
	global    bool
	version   int64
	cancel    context.CancelFunc
	done      chan string
}

func (s *session) startSignIn(server registeredServer, version int64) (string, error) {
	if server.Transport != "https" || server.Target != notionResource || server.validate() != nil {
		return "", errors.New("Browser sign-in is available for the hosted Notion MCP endpoint only.")
	}
	if j := s.signIn; j != nil {
		select {
		case <-j.done:
		default:
			return "", errors.New("Another sign-in is in progress.")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	j := &signInJob{rand.Text(), server.ID, server.global, version, cancel, make(chan string, 1)}
	s.signIn = j
	go func() {
		defer cancel()
		j.done <- notionLogin(ctx, http.DefaultTransport, func(target string) error { return exec.CommandContext(ctx, "/usr/bin/open", target).Run() })
	}()
	return j.token, nil
}
func (s *session) cancelSignIn(token string) error {
	if s.signIn == nil || token == "" || token != s.signIn.token {
		return errSignIn
	}
	s.signIn.cancel()
	s.signIn.token = ""
	return nil
}
func (s *session) readSignIn(token string, server registeredServer, version int64) (string, error) {
	j := s.signIn
	if j == nil || token == "" || j.token != token || j.global != server.global || j.id != server.ID || j.version != version || server.Target != notionResource || server.Transport != "https" {
		return "", errSignIn
	}
	select {
	case value := <-j.done:
		s.signIn = nil
		if value == "" {
			return "", errSignIn
		}
		return value, nil
	default:
		return "", nil
	}
}

// Use an ephemeral public client tied to this loopback port. Keep only the
// access token in Keychain. No refresh token, callback or error goes to WebKit.
func notionLogin(ctx context.Context, transport http.RoundTripper, open func(string) error) string {
	client := &http.Client{Transport: transport, Timeout: discoveryTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	read := func(endpoint string, body any, out any) bool {
		method := http.MethodGet
		var data []byte
		if body != nil {
			method = http.MethodPost
			data, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(data))
		if err != nil {
			return false
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300 && json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out) == nil
	}
	var meta struct {
		Issuer    string   `json:"issuer"`
		Register  string   `json:"registration_endpoint"`
		Authorize string   `json:"authorization_endpoint"`
		Token     string   `json:"token_endpoint"`
		Methods   []string `json:"code_challenge_methods_supported"`
	}
	if !read(notionIssuer+"/.well-known/oauth-authorization-server", nil, &meta) || meta.Issuer != notionIssuer || !slices.Contains(meta.Methods, "S256") {
		return ""
	}
	for _, endpoint := range []string{meta.Register, meta.Authorize, meta.Token} {
		u, err := url.Parse(endpoint)
		if err != nil || u.User != nil || u.Scheme+"://"+u.Host != notionIssuer || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(endpoint, notionIssuer+"/") {
			return ""
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return ""
	}
	defer ln.Close()
	host := ln.Addr().String()
	redirect := "http://" + host + "/callback"
	var registration struct {
		ID string `json:"client_id"`
	}
	if !read(meta.Register, map[string]any{"client_name": "GhostPlex Desktop", "redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"}, &registration) || registration.ID == "" || !plainSetting(registration.ID, 2048) {
		return ""
	}
	cfg := oauth2.Config{ClientID: registration.ID, RedirectURL: redirect, Endpoint: oauth2.Endpoint{AuthURL: meta.Authorize, TokenURL: meta.Token, AuthStyle: oauth2.AuthStyleInParams}}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	codes := make(chan string, 1)
	listener := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 16384, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != "GET" || r.Host != host || r.URL.Path != "/callback" || q.Get("state") != state || q.Get("iss") != notionIssuer {
			http.Error(w, "Invalid callback", 400)
			return
		}
		code := q.Get("code")
		if q.Has("error") {
			code = ""
		}
		io.WriteString(w, "Return to GhostPlex to check sign-in. You can close this tab.")
		select {
		case codes <- code:
		default:
		}
	})}
	go listener.Serve(ln)
	defer listener.Close()
	resource := oauth2.SetAuthURLParam("resource", notionResource)
	if open(cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), resource, oauth2.SetAuthURLParam("prompt", "consent"))) != nil {
		return ""
	}
	select {
	case <-ctx.Done():
		return ""
	case code := <-codes:
		if code == "" {
			return ""
		}
		token, err := cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), code, oauth2.VerifierOption(verifier), resource)
		if err != nil || !token.Valid() || !strings.EqualFold(token.Type(), "Bearer") {
			return ""
		}
		return token.AccessToken
	}
}
