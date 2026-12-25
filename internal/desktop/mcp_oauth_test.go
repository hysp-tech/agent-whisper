package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNotionLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var redirect, challenge string
	const metadata = `{"issuer":"https://mcp.notion.com","registration_endpoint":"https://mcp.notion.com/register","authorization_endpoint":"https://mcp.notion.com/authorize","token_endpoint":"https://mcp.notion.com/token","code_challenge_methods_supported":["S256"]}`
	fake := oauthTransport(func(r *http.Request) (*http.Response, error) {
		var data string
		switch r.Method + " " + r.URL.String() {
		case "GET " + notionIssuer + "/.well-known/oauth-authorization-server":
			data = metadata
		case "POST " + notionIssuer + "/register":
			var reg struct {
				URIs []string `json:"redirect_uris"`
				Auth string   `json:"token_endpoint_auth_method"`
			}
			if json.NewDecoder(r.Body).Decode(&reg) != nil || len(reg.URIs) != 1 || reg.Auth != "none" || !strings.HasPrefix(reg.URIs[0], "http://127.0.0.1:") {
				t.Fatal("invalid client")
			}
			redirect = reg.URIs[0]
			data = `{"client_id":"local"}`
		case "POST " + notionIssuer + "/token":
			if r.ParseForm() != nil || r.Form.Get("code") != "fixture" || r.Form.Get("client_id") != "local" || r.Form.Get("redirect_uri") != redirect || r.Form.Get("resource") != notionResource || r.Form.Get("code_verifier") == "" || oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")) != challenge {
				t.Fatal("unexpected code exchange")
			}
			data = `{"access_token":"sample-token","token_type":"Bearer","refresh_token":"not-retained"}`
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	got := notionLogin(ctx, fake, func(target string) error {
		u, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		challenge = q.Get("code_challenge")
		if !strings.HasPrefix(target, notionIssuer+"/authorize?") || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != redirect || q.Get("resource") != notionResource {
			t.Fatal("invalid authorization request")
		}
		for _, tc := range []struct {
			state, issuer string
			status        int
		}{{"wrong", notionIssuer, 400}, {q.Get("state"), "https://other.invalid", 400}, {q.Get("state"), notionIssuer, 200}} {
			callback := url.Values{"code": {"fixture"}, "state": {tc.state}, "iss": {tc.issuer}}
			req, err := http.NewRequestWithContext(ctx, "GET", redirect+"?"+callback.Encode(), nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatal("callback status", resp.StatusCode)
			}
		}
		return nil
	})
	if got != "sample-token" {
		t.Fatal("sign-in failed")
	}
	bad := oauthTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatal("contacted unexpected registration endpoint")
		}
		data := strings.Replace(metadata, notionIssuer+"/register", "https://other.invalid/register", 1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	if notionLogin(ctx, bad, func(string) error { t.Fatal("opened browser"); return nil }) != "" {
		t.Fatal("untrusted endpoint accepted")
	}
}

func TestMCPLoginBinding(t *testing.T) {
	s := registrySession(t)
	ctx := t.Context()
	if _, err := s.startSignIn(registeredServer{serverConfig: serverConfig{Name: "Other", Transport: "https", Target: "https://example.invalid/mcp"}}, 0); err == nil {
		t.Fatal("unknown provider")
	}
	edit := environmentEdit{Environment: "default", Config: serverConfig{Name: "Notion", Transport: "https", Target: notionResource}}
	view := editRegistry(t, s, "saveServer", 0, edit)
	server := view.Environments[0].Servers[0]
	edit.Server = server.ID
	job := &signInJob{id: server.ID, token: "job", version: view.Version, done: make(chan string, 1), cancel: func() {}}
	s.signIn = job
	job.done <- "private-value"
	server.global = true
	if _, err := s.readSignIn("job", server, view.Version); !errors.Is(err, errSignIn) {
		t.Fatal("wrong scope")
	}
	res, err := s.handle(ctx, request{Action: "readSignIn", Token: "job", Base: view.Version, EnvironmentEdit: edit})
	if err != nil {
		t.Fatal(err)
	}
	v := res.(environmentView)
	raw, _ := json.Marshal(v)
	saved := v.Environments[0].Servers[0]
	if !saved.OAuth || !saved.Enabled || saved.Last != nil || strings.Contains(string(raw), "private-value") || len(s.envVault.(fakeVault)) != 1 {
		t.Fatal("sign-in storage")
	}
	v = editRegistry(t, s, "signOut", v.Version, edit)
	if v.Environments[0].Servers[0].Enabled || len(s.envVault.(fakeVault)) != 0 {
		t.Fatal("sign-out did not clear token")
	}
}
