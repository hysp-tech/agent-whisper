package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeVault map[string]string

func (v fakeVault) get(k string) (string, error) {
	if v[k] == "" {
		return "", errors.New("private vault error")
	}
	return v[k], nil
}
func (v fakeVault) put(k, data string) error {
	if v == nil {
		return errors.New("private vault error")
	}
	v[k] = data
	return nil
}
func (v fakeVault) remove(k string) error { delete(v, k); return nil }
func registrySession(t *testing.T) *session {
	s := &session{project: project.Project{Space: t.TempDir()}, envVault: fakeVault{}}
	t.Cleanup(s.shutdown)
	return s
}
func editRegistry(t *testing.T, s *session, action string, base int64, edit environmentEdit) environmentView {
	t.Helper()
	v, err := s.handle(t.Context(), request{Action: action, Base: base, EnvironmentEdit: edit})
	if err != nil {
		t.Fatal(action, err)
	}
	return v.(environmentView)
}

func TestEnvironmentRegistry(t *testing.T) {
	s := registrySession(t)
	v := editRegistry(t, s, "environments", 0, environmentEdit{})
	if v.Version != 0 || len(v.Environments) != 1 {
		t.Fatal(v)
	}
	v = editRegistry(t, s, "saveEnvironment", 0, environmentEdit{Name: "Research"})
	id := v.Environments[1].ID
	e := environmentEdit{Environment: id, Config: serverConfig{Name: "Test", Transport: "https", Target: "https://example.invalid/mcp", Keys: []string{"Bearer"}}, Values: map[string]string{"Bearer": "private-value"}}
	v = editRegistry(t, s, "saveServer", 1, e)
	e.Server = v.Environments[1].Servers[0].ID
	if s.discovery != nil || e.Server == "" {
		t.Fatal("save started a test or omitted id")
	}
	raw := s.respond(`{"Action":"environments"}`)
	if strings.Contains(raw, "private-value") || strings.Contains(raw, "Refs") || !strings.Contains(raw, `"Keys":["Bearer"]`) {
		t.Fatal(raw)
	}
	file, err := os.ReadFile(filepath.Join(s.project.Space, "environments.sqlite"))
	if err != nil || bytes.Contains(file, []byte("private-value")) {
		t.Fatal("database", err)
	}
	vault := s.envVault.(fakeVault)
	if len(vault) != 1 {
		t.Fatal("missing Keychain entry")
	}
	e.Values = nil
	e.Config.Name = "Renamed"
	v = editRegistry(t, s, "saveServer", 2, e)
	if v.Environments[1].Servers[0].Name != "Renamed" || len(vault) != 1 {
		t.Fatal(v)
	}
	e.Config.Target = "https://different.invalid/mcp"
	if _, err := s.handle(t.Context(), request{Action: "saveServer", Base: 3, EnvironmentEdit: e}); err == nil {
		t.Fatal("redirected a saved credential")
	}
	e.Values = map[string]string{"Bearer": "replacement"}
	editRegistry(t, s, "saveServer", 3, e)
	if len(vault) != 1 {
		t.Fatal("orphaned old item")
	}
	for _, data := range vault {
		if strings.Contains(data, "private-value") {
			t.Fatal("old value retained")
		}
	}
	if _, err := s.handle(t.Context(), request{Action: "startDiscovery", Base: 3, EnvironmentEdit: e}); !errors.Is(err, errStaleRegistry) {
		t.Fatal("stale", err)
	}
	editRegistry(t, s, "enableServer", 4, e)
	if _, err := s.handle(t.Context(), request{Action: "startDiscovery", Base: 5, EnvironmentEdit: e}); err == nil || s.discovery != nil {
		t.Fatal("disabled server started")
	}
	editRegistry(t, s, "deleteEnvironment", 5, e)
	if len(vault) != 0 {
		t.Fatal("did not remove Keychain item")
	}
	if _, err := s.handle(t.Context(), request{Action: "deleteEnvironment", Base: 6, EnvironmentEdit: environmentEdit{Environment: "default"}}); err == nil {
		t.Fatal("deleted last environment")
	}
}

func TestEnvironmentRejectInvalidAndFailedSaves(t *testing.T) {
	for _, target := range []string{"http://example.org", "https://user@example.org", "https://example.org?token=bad", "https://example.org#fragment", "https:///mcp"} {
		if (serverConfig{Name: "Test", Transport: "https", Target: target}).validate() == nil {
			t.Error(target)
		}
	}
	for _, keys := range [][]string{{"bad=name"}, {"A", "A"}, {"HOME"}, {"PATH"}, {"9key"}} {
		if (serverConfig{Name: "Test", Transport: "stdio", Target: "/bin/test", Keys: keys}).validate() == nil {
			t.Error(keys)
		}
	}
	s := registrySession(t)
	s.envVault = fakeVault(nil)
	raw := s.respond(`{"Action":"saveServer","EnvironmentEdit":{"Environment":"default","Config":{"Transport":"stdio","Target":"/usr/bin/foo","Name":"Foo","Keys":["VAR"]},"Values":{"VAR":"never-echo"}}}`)
	if !strings.Contains(raw, "Keychain") || strings.Contains(raw, "private vault") || strings.Contains(raw, "never-echo") {
		t.Fatal(raw)
	}
	if editRegistry(t, s, "environments", 0, environmentEdit{}).Version != 0 {
		t.Fatal("failed save committed")
	}
	ctx := t.Context()
	db, v, err := openRegistry(ctx, s.project.Space)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	editRegistry(t, s, "saveEnvironment", 0, environmentEdit{Name: "Another window"})
	if !errors.Is(v.commit(ctx, db), errStaleRegistry) {
		t.Fatal("concurrent overwrite")
	}
}

func fixtureMCP(calls *atomic.Int32) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1"}, &mcp.ServerOptions{PageSize: 1})
	for _, name := range []string{"weather", "docs"} {
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: "private server metadata"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			calls.Add(1)
			return nil, nil, nil
		})
	}
	return server
}
func TestDiscoveryHTTPS(t *testing.T) {
	var calls, redirects, auth atomic.Int32
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return fixtureMCP(&calls) }, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Error("missing bearer")
			w.WriteHeader(401)
			return
		}
		auth.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/never", http.StatusTemporaryRedirect)
		case "/never":
			redirects.Add(1)
			w.WriteHeader(401)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	probe := func(path string) discoveryResult {
		return discoverTools(ctx, registeredServer{serverConfig: serverConfig{Transport: "https", Target: srv.URL + path}}, map[string]string{"Bearer": "fake-token"}, srv.Client().Transport)
	}
	result := probe("/mcp")
	if result.Error != "" || !slices.Equal(result.Tools, []string{"docs", "weather"}) || calls.Load() != 0 || auth.Load() == 0 {
		t.Fatal(result)
	}
	if failed := probe("/redirect"); failed.Error == "" || strings.Contains(failed.Error, "fake-token") || redirects.Load() != 0 {
		t.Fatal(failed)
	}
}

// Re-exec only this fixture with the explicit test variable. Never load a
// real MCP installation, contact a provider, or open the system Keychain.
func TestDiscoveryStdioFixture(t *testing.T) {
	if os.Getenv("GP_TEST_STDIO") != "fixture-value" {
		return
	}
	if os.Getenv("GP_DO_NOT_INHERIT") != "" || os.Getenv("HOME") != os.Getenv("TMPDIR") {
		os.Exit(2)
	}
	var calls atomic.Int32
	if err := fixtureMCP(&calls).Run(context.Background(), &mcp.StdioTransport{}); err != nil || calls.Load() != 0 {
		os.Exit(3)
	}
	os.Exit(0)
}
func TestDiscoveryStdio(t *testing.T) {
	t.Setenv("GP_DO_NOT_INHERIT", "private")
	s := registrySession(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e := environmentEdit{Environment: "default", Config: serverConfig{Name: "Example", Transport: "stdio", Target: exe, Args: []string{"-test.run=^TestDiscoveryStdioFixture$"}, Keys: []string{"GP_TEST_STDIO"}}, Values: map[string]string{"GP_TEST_STDIO": "fixture-value"}}
	v := editRegistry(t, s, "saveServer", 0, e)
	e.Server = v.Environments[0].Servers[0].ID
	e.Values = nil
	cfg := e.Config
	e.Config = serverConfig{Target: "/nonexistent"}
	start := request{Action: "startDiscovery", EnvironmentEdit: e, Base: 1}
	ticket, err := s.handle(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	poll := start
	poll.Action = "readDiscovery"
	poll.Token = ticket.(string)
	deadline := time.Now().Add(8 * time.Second)
	for {
		view, err := s.handle(t.Context(), poll)
		if err != nil {
			t.Fatal(err)
		}
		if view != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(15 * time.Millisecond)
	}
	v = editRegistry(t, s, "environments", 0, environmentEdit{})
	last := v.Environments[0].Servers[0].Last
	if last == nil || last.At == "" || last.Error != "" || !slices.Equal(last.Tools, []string{"docs", "weather"}) {
		t.Fatal(last)
	}
	data, _ := json.Marshal(v)
	if bytes.Contains(data, []byte("private server metadata")) || bytes.Contains(data, []byte("fixture-value")) {
		t.Fatal("private data persisted")
	}
	start.Base = 2
	ticket, err = s.handle(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	e.Config = cfg
	e.Config.Name = "Changed"
	// Another window changes the registry while discovery runs.
	other := &session{project: s.project, envVault: s.envVault}
	v = editRegistry(t, other, "saveServer", 2, e)
	if v.Environments[0].Servers[0].Last != nil {
		t.Fatal("edit kept results")
	}
	poll.Base = 2
	poll.Token = ticket.(string)
	if _, err := s.handle(t.Context(), poll); !errors.Is(err, errStaleRegistry) {
		t.Fatal("accepted stale result", err)
	}
	if err := s.cancelDiscovery(poll.Token); err != nil {
		t.Fatal(err)
	}
}
