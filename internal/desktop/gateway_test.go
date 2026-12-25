//go:build darwin || linux

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hysp-tech/ghostplex/internal/sac"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Use the actual read-only server with a temporary space and no provider.
func TestGatewayServerFixture(t *testing.T) {
	space := os.Getenv("GP_FIXTURE_SPACE")
	if space == "" {
		return
	}
	store, err := sac.Open(space, "discovery", true)
	if err != nil {
		os.Exit(2)
	}
	err = store.Server(false).Run(context.Background(), &mcp.StdioTransport{})
	store.Close()
	if err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

const sampleCall = "```ghostplex-tool\n" + `{"tool":"ghostplex_resume","arguments":{"thread":"main","after":0}}` + "\n```"

func gatewayFixture(t *testing.T) (*session, toolPolicy, environmentEdit) {
	t.Helper()
	encoded, _ := json.Marshal(sampleCall)
	s := chatFixture(t, `case "$0" in
 *codex) printf '%s' '`+sampleCall+`' ;;
 *) printf '%s' '{"type":"result","subtype":"success","result":`+string(encoded)+`}' ;;
esac`)
	s.envVault = fakeVault{}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e := environmentEdit{Environment: "default", Config: serverConfig{Name: "Test", Transport: "stdio", Target: exe, Args: []string{"-test.run=^TestGatewayServerFixture$"}, Keys: []string{"GP_FIXTURE_SPACE"}}, Values: map[string]string{"GP_FIXTURE_SPACE": s.project.Space}}
	v := editRegistry(t, s, "saveServer", 0, e)
	e.Values = nil
	e.Server = v.Environments[0].Servers[0].ID
	r := request{Action: "startDiscovery", Base: v.Version, EnvironmentEdit: e}
	token, err := s.handle(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	r.Action = "readDiscovery"
	r.Token = token.(string)
	v = pollResult(t, s, r).(environmentView)
	last := v.Environments[0].Servers[0].Last
	if last.Error != "" || last.Inputs["ghostplex_resume"]["thread"] != "string (required)" {
		t.Fatal(last)
	}
	return s, toolPolicy{Mode: "custom", MCP: last.Ticket + ":ghostplex_resume"}, e
}
func pollResult(t *testing.T, s *session, r request) any {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		result, err := s.handle(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if result != nil {
			return result
		}
	}
	t.Fatal("timeout", r.Action)
	return nil
}
func TestReviewedMCPAcrossHarnesses(t *testing.T) {
	s, p, _ := gatewayFixture(t)
	ctx := t.Context()
	save := request{Client: "codex", Thread: "main", Tools: p, SetDefault: true}
	if err := s.saveTools(ctx, save); err != nil {
		t.Fatal(err)
	}
	if fresh, err := s.conversation(ctx, "fresh", 0); err != nil || fresh.Tools != p || fresh.DefaultTools != p {
		t.Fatal("new chat default", fresh, err)
	}
	for _, client := range []string{"codex", "claude", "cursor"} {
		r := chatRequest(t, s, client, "resume main")
		r.Tools = p
		r.Action = "chatPreview"
		prompt, err := s.chat(ctx, r)
		if err != nil || !strings.Contains(prompt, "ghostplex_resume") || !strings.Contains(prompt, "string (required)") {
			t.Fatal(prompt, err)
		}
		for _, hidden := range []string{s.project.Space, "GP_FIXTURE_SPACE", "ghostplex_queue", p.MCP, "only shared"} {
			if strings.Contains(prompt, hidden) {
				t.Fatal("private or unselected data leaked", hidden)
			}
		}
		r.Action = "chatSend"
		if _, err := s.chat(ctx, r); err != nil {
			t.Fatal(err)
		}
		c := waitChat(t, s, "completed")
		if c.PendingMCP != "ghostplex_resume" || s.gateway != nil || trace(t, "stdin") != prompt {
			t.Fatal(client, c.latest(), c.PendingMCP)
		}
		req := request{Action: "startMCP", Thread: "main", ID: c.latest().ID, Tools: p}
		if _, err := s.handle(ctx, req); err == nil {
			t.Fatal("no review")
		}
		req.Action = "reviewMCP"
		plan, err := s.handle(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		review := plan.(gatewayReview)
		if review.Token == "" || !strings.Contains(review.Arguments, `"thread": "main"`) || review.Server.Target == "" || s.gateway != nil {
			t.Fatal(review)
		}
		req.Action = "startMCP"
		req.Token = review.Token
		token, err := s.handle(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		result := pollResult(t, s, request{Action: "readMCP", Thread: "main", Token: token.(string)}).(gatewayResult)
		if result.State != "completed" || !strings.Contains(result.Output, "only shared") {
			t.Fatal(result)
		}
		if _, err := s.handle(ctx, req); err == nil {
			t.Fatal("replayed")
		}
		after, err := s.conversation(ctx, "main", 0)
		if err != nil || after.PendingMCP != "" || len(after.latest().Activity) != 1 || after.latest().Activity[0].Kind != "mcp-completed" {
			t.Fatal(after, err)
		}
		raw, _ := json.Marshal(after)
		if strings.Contains(string(raw), "only shared") {
			t.Fatal("stored result")
		}
	}
}
func TestMCPRevocation(t *testing.T) {
	s, p, e := gatewayFixture(t)
	ctx := t.Context()
	for _, bad := range []string{p.MCP + "\n" + p.MCP, "wrong:ghostplex_resume", p.MCP + "_other"} {
		if _, err := s.resolveTools(ctx, bad); err == nil {
			t.Fatal(bad)
		}
	}
	if err := s.saveTools(ctx, request{Thread: "main", Client: "codex", Tools: p}); err != nil {
		t.Fatal(err)
	}
	r := chatRequest(t, s, "codex", "resume main")
	r.Tools = p
	if _, err := s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	c := waitChat(t, s, "completed")
	req := request{Action: "reviewMCP", Thread: "main", ID: c.latest().ID, Tools: p}
	plan, err := s.handle(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	editRegistry(t, s, "enableServer", 2, e)
	req.Action = "startMCP"
	req.Token = plan.(gatewayReview).Token
	if _, err := s.handle(ctx, req); !errors.Is(err, errSelection) || s.gateway != nil {
		t.Fatal("stale approval", err)
	}
	if _, err := s.handle(ctx, request{Action: "enableServer", Base: 3, EnvironmentEdit: e, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.resolveTools(ctx, p.MCP); err == nil {
		t.Fatal("reactivated stale grant")
	}
	if err := s.saveTools(ctx, request{Thread: "main", Client: "codex", PreviousTools: p}); err != nil {
		t.Fatal(err)
	}
}
func TestProposalBoundary(t *testing.T) {
	for _, bad := range []string{"example\n" + sampleCall, sampleCall + " trailing", sampleCall + sampleCall, strings.Replace(sampleCall, "ghostplex_resume", "ghostplex_publish", 1), strings.Replace(sampleCall, `"after":0}`, `"after":0},"extra":1`, 1), strings.Replace(sampleCall, "ghostplex-tool", "json", 1)} {
		if parseProposal(bad, "ticket:ghostplex_resume") != nil {
			t.Fatal(bad)
		}
	}
	nested := strings.Replace(sampleCall, `"after":0`, `"after":`+strings.Repeat("[", 40)+"0"+strings.Repeat("]", 40), 1)
	if parseProposal(nested, "ticket:ghostplex_resume") != nil {
		t.Fatal("deeply nested arguments")
	}
	if parseProposal(sampleCall, "") != nil {
		t.Fatal("ordinary chat")
	}
}
func TestGatewayHTTPS(t *testing.T) {
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "sample", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(ctx context.Context, r *mcp.CallToolRequest, in struct {
		Text string `json:"text"`
	}) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Text}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-secret" {
			t.Error("missing bearer")
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	tool := gatewayTool{Name: "echo", server: registeredServer{serverConfig: serverConfig{Transport: "https", Target: srv.URL}}}
	call := func(text string) (string, error) {
		return invokeTool(t.Context(), tool, map[string]any{"text": text}, map[string]string{"Bearer": "fake-secret"}, srv.Client().Transport)
	}
	if _, err := call("changed"); err == nil || calls.Load() != 0 {
		t.Fatal("mismatched input")
	}
	tool.Inputs = map[string]string{"text": "string (required)"}
	if got, err := call("test"); err != nil || got != "test" {
		t.Fatal(got, err)
	}
	for _, value := range []string{"echo fake-secret", strings.Repeat("a", 16385)} {
		if got, err := call(value); err == nil || got != "" || strings.Contains(err.Error(), "fake-secret") {
			t.Fatal("sensitive or oversized output", err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}
