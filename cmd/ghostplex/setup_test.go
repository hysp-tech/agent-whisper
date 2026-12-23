package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// All writes (including the macOS global profile test) stay in temporary
// directories. Use the actual built server and generated shell commands.
func TestSetup(t *testing.T) {
	bin, err := filepath.EvalSymlinks(buildBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GHOSTPLEX_HOME", filepath.Join(home, "private"))
	t.Chdir(t.TempDir())
	p, err := project.SetupTarget()
	if err != nil {
		t.Fatal(err)
	}
	p.Binary = bin
	run := func(answers string) string {
		t.Helper()
		s, err := p.Discover()
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := guide(s, bufio.NewScanner(strings.NewReader(answers)), &out); err != nil {
			t.Fatalf("%s: %v", out.String(), err)
		}
		return out.String()
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	missing := func(path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected file: %s (%v)", path, err)
		}
	}
	preview := exec.Command(bin, "setup", "-dry-run")
	// Detect a client on PATH but never execute it.
	if err := os.Symlink(bin, filepath.Join(filepath.Dir(bin), "gemini")); err != nil {
		t.Fatal(err)
	}
	preview.Env = append(os.Environ(), "PATH="+filepath.Dir(bin))
	if out, err := preview.CombinedOutput(); err != nil || !strings.Contains(string(out), "[x] gemini") || !strings.Contains(string(out), "Dry run") {
		t.Fatalf("%s: %v", out, err)
	}
	for _, answers := range []string{"q\n", "claude\n\n\n\n", "claude\nwrite\nauto\napply\n", "claude\n"} {
		if out := run(answers); !strings.Contains(out, "Cancelled") {
			t.Fatal(out)
		}
	}
	missing(p.Space)
	missing(".mcp.json")
	out := run("claude codex gemini\n\n\nwrite\nauto\nread\napply auto\n")
	for _, text := range []string{"AUTO-PUBLISH", "MCP review-only | ghostplex_delegate, ghostplex_find, ghostplex_handoffs, ghostplex_propose, ghostplex_queue, ghostplex_resume", "MCP read-only | ghostplex_find, ghostplex_handoffs, ghostplex_queue, ghostplex_resume", "automatic marked checkpoints ON"} {
		if !strings.Contains(out, text) {
			t.Fatal(text, out)
		}
	}
	missing(".cursor/mcp.json")
	if strings.Contains(read(".claude/settings.local.json"), `"Stop"`) || !strings.Contains(read(".gemini/settings.json"), `"-read-only"`) {
		t.Fatal("unexpected scope")
	}
	var hooks struct {
		Hooks map[string][]struct{ Hooks []struct{ Command string } }
	}
	if err := json.Unmarshal([]byte(read(".codex/hooks.json")), &hooks); err != nil {
		t.Fatal(err)
	}
	event := func(name, reply string) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"session_id": "s", "hook_event_name": name, "last_assistant_message": reply})
		cmd := exec.Command("sh", "-c", hooks.Hooks[name][0].Hooks[0].Command)
		cmd.Stdin = strings.NewReader(string(payload))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return string(out)
	}
	if err := p.SetPickup("codex", true); err != nil {
		t.Fatal(err)
	}
	marker := regexp.MustCompile(`GhostPlex\[[A-Z0-9]+\]: `).FindString(event("UserPromptSubmit", ""))
	if marker == "" || !strings.Contains(event("Stop", marker+"finished test"), "revision 1") {
		t.Fatal("no auto checkpoint")
	}
	// A pending marker must not override a subsequent permission downgrade.
	marker = regexp.MustCompile(`GhostPlex\[[A-Z0-9]+\]: `).FindString(event("UserPromptSubmit", ""))
	const config = ".codex/config.toml"
	writer := read(config)
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Connect("codex", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if marker == "" || strings.TrimSpace(event("Stop", marker+"should not publish")) != "{}" || strings.Contains(event("UserPromptSubmit", ""), "GhostPlex[") {
		t.Fatal("auto checkpoint remained active after downgrade")
	}
	if report, err := p.Doctor(t.Context()); err == nil || !strings.Contains(report, "matching writer settings") {
		t.Fatal(report, err)
	}
	if err := os.WriteFile(config, []byte(writer), 0600); err != nil {
		t.Fatal(err)
	}
	before := read(".codex/hooks.json")
	if out := run("codex\nreceive\napply\n"); !strings.Contains(out, "Keep queue pickup") || strings.Contains(out, "AUTO-PUBLISH") || strings.Contains(event("UserPromptSubmit", ""), "GhostPlex[") || strings.TrimSpace(event("Stop", marker+"again")) != "{}" {
		t.Fatal(out)
	}
	if before != read(".codex/hooks.json") {
		t.Fatal("rewrote unrelated hooks")
	}
	if err := os.Remove(".claude/settings.local.json"); err != nil {
		t.Fatal(err)
	}
	if out := run("claude\n\napply\n"); !strings.Contains(out, "create") || !strings.Contains(read(".claude/settings.local.json"), "UserPromptSubmit") {
		t.Fatal(out)
	}
	if out := run("claude\n\napply\n"); strings.Contains(out, "merge ") || strings.Contains(out, "create ") {
		t.Fatal(out)
	}
	if err := p.SetPickup("claude", true); err != nil {
		t.Fatal(err)
	}
	run("claude\noff\napply\n")
	b, err := project.ReadBinding(p.Space)
	if err != nil || b.ThreadFor("codex") != "main" || b.ThreadFor("claude") != "" || !b.PicksUp("codex") || len(b.Pickup) != 1 {
		t.Fatal(b, err)
	}
	run("codex\noff\napply\n")
	missing(filepath.Join(p.Space, "follow.json"))
	if runtime.GOOS == "darwin" {
		path := filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		const untouched = `{"unrelated":"not-for-output"}`
		if err := os.WriteFile(path, []byte(untouched), 0600); err != nil {
			t.Fatal(err)
		}
		if out := run("desktop\n\napply\n"); read(path) != untouched || !strings.Contains(out, "GLOBAL:") {
			t.Fatal(out)
		}
		if out := run("codex desktop\nauto\n\napply global\n"); read(path) != untouched || !strings.Contains(out, "apply auto global") {
			t.Fatal(out)
		}
		if out := run("desktop\n\napply global\n"); !strings.Contains(read(path), "not-for-output") || strings.Contains(out, "not-for-output") || !strings.Contains(out, "MCP read-only | ghostplex_find, ghostplex_handoffs, ghostplex_queue, ghostplex_resume") {
			t.Fatal(out)
		}

		reader := read(path)
		if out := run("desktop\nreview\napply\n"); read(path) != reader || !strings.Contains(out, "draft replies and handoffs as claude") {
			t.Fatal(out)
		}
		if out := run("desktop\nreview\napply global\n"); !strings.Contains(out, "MCP review-only | ghostplex_delegate, ghostplex_find, ghostplex_handoffs, ghostplex_propose, ghostplex_queue, ghostplex_resume") || strings.Contains(out, "ghostplex_publish") || strings.Contains(out, "not-for-output") {
			t.Fatal(out)
		}
		review := read(path)
		if out := run("desktop\n\napply global\n"); read(path) != review || !strings.Contains(out, "MCP review-only → MCP review-only") {
			t.Fatal(out)
		}
		testGlobalHandoff(t, p, review, "desktop", "mcpServers", "claude")
		run("desktop\nread\napply global\n")
		if read(path) != reader || p.DashboardGlobal("desktop") != project.Reader {
			t.Fatal("did not restore the original reader")
		}
		missing(filepath.Join(p.Space, "follow.json"))
	}
	muse := filepath.Join(home, ".config", "muse", "settings.json")
	if out := run("muse\nreview\napply\n"); !strings.Contains(out, "apply global") {
		t.Fatal(out)
	}
	missing(muse)
	if out := run("muse\n\napply global\n"); !strings.Contains(out, "MCP read-only | ghostplex_find") || p.DashboardGlobal("muse") != project.Reader {
		t.Fatal(out)
	}
	if out := run("muse\nreview\napply global\n"); !strings.Contains(out, "MCP review-only | ghostplex_delegate") || strings.Contains(out, "ghostplex_publish") {
		t.Fatal(out)
	}
	testGlobalHandoff(t, p, read(muse), "muse", "mcp_servers", "muse")
	if p.LastCall("muse", project.ReviewOnly) == "" {
		t.Fatal("no Muse call marker")
	}
	missing(filepath.Join(p.Space, "follow.json"))
}

// Exercise the exact global entry in a temporary profile, without Claude or a CLI login.
func testGlobalHandoff(t *testing.T, p project.Project, settings, clientName, key, agent string) {
	t.Helper()
	var profile map[string]json.RawMessage
	var servers map[string]struct {
		Command string
		Args    []string
	}
	if err := json.Unmarshal([]byte(settings), &profile); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(profile[key], &servers); err != nil {
		t.Fatal(err)
	}
	server := servers["ghostplex"]
	if server.Command != p.Binary || p.DashboardGlobal(clientName) != project.ReviewOnly {
		t.Fatal(server)
	}
	ctx := t.Context()
	store, err := sac.Open(p.Space, "user", false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	thread := "discussion-" + agent
	if _, err := store.Publish(ctx, sac.Publish{Thread: thread, Kind: "handoff", To: agent, Text: "Discuss two options."}); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "chat-test", Version: "1"}, nil)
	cmd := exec.CommandContext(ctx, server.Command, server.Args...)
	cmd.Dir = t.TempDir()
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args, out any) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError {
			t.Fatal(name, result, err)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
	var queue sac.QueuePage
	call("ghostplex_queue", sac.QueueQuery{Lane: "incoming"}, &queue)
	if queue.Agent != agent || len(queue.Items) != 1 || queue.Items[0].Thread != thread {
		t.Fatal(queue)
	}
	var page sac.Page
	call("ghostplex_resume", sac.Resume{Thread: thread}, &page)
	ack := sac.Publish{Thread: thread, Base: page.Head, Kind: "ack", Status: "accepted", HandoffRev: 1, Text: "Ready to discuss."}
	var proposal sac.Proposal
	call("ghostplex_propose", ack, &proposal)
	drafts, err := store.Drafts(ctx, proposal.ID)
	if err != nil || proposal.ID == 0 || len(drafts) != 1 || drafts[0].Agent != agent || drafts[0].Publish != ack {
		t.Fatal(drafts, err)
	}
	if result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "ghostplex_publish", Arguments: ack}); err == nil && !result.IsError {
		t.Fatal("global connection published directly")
	}
	var list sac.HandoffPage
	call("ghostplex_handoffs", sac.HandoffQuery{Thread: thread, To: agent}, &list)
	if len(list.Handoffs) != 1 || list.Handoffs[0].Status != "pending" {
		t.Fatal(list)
	}
}
