package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
)

// Exercise the exact MCP command and shell hook written by the installer.
// Only the host is simulated; no global client files are read or changed.
func TestProjectOnboarding(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "GhostPlex's local build")
	if err := os.Rename(buildBinary(t), bin); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHOSTPLEX_HOME", filepath.Join(base, "user's private space"))
	root := filepath.Join(base, "project")
	subdir := filepath.Join(root, "src")
	if err := os.MkdirAll(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	dir := root
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if run("init") != run("init") {
		t.Fatal("init changed project")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatalf("init modified checkout: %v %v", files, err)
	}
	dir = subdir
	run("connect", "-dry-run", "codex")
	if _, err := os.Stat(filepath.Join(root, ".codex")); !os.IsNotExist(err) {
		t.Fatal("preview wrote config")
	}
	run("connect", "codex")
	run("connect", "-review-only", "claude")
	run("connect", "-read-only", "cursor")
	run("follow", "-dry-run", ".")
	if _, err := os.Stat(filepath.Join(root, ".claude")); !os.IsNotExist(err) {
		t.Fatal("preview wrote hook")
	}
	if status := run("status"); !strings.Contains(status, "Follow: off") || !strings.Contains(status, "cursor: MCP read-only") {
		t.Fatal(status)
	}
	run("follow", ".")
	if status := run("status"); strings.Count(status, "following main") != 2 {
		t.Fatal(status)
	}
	var codex struct {
		Servers map[string]struct {
			Command string   `toml:"command"`
			Args    []string `toml:"args"`
		} `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(read(".codex/config.toml"), &codex); err != nil {
		t.Fatal(err)
	}
	spec := codex.Servers["ghostplex"]
	cmd := exec.Command(spec.Command, spec.Args...)
	cmd.Dir = base
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "codex", Version: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	publish := func(thread string, rev int64, text string) {
		t.Helper()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "ghostplex_publish", Arguments: sac.Publish{Thread: thread, Kind: "message", Base: rev, Text: text}})
		if err != nil || result.IsError {
			t.Fatalf("publish: %v %v", err, result)
		}
	}
	const path = ".claude/settings.local.json"
	installed := string(read(path))
	var settings struct {
		Hooks map[string][]struct{ Hooks []struct{ Command string } }
	}
	if err := json.Unmarshal([]byte(installed), &settings); err != nil {
		t.Fatal(err)
	}
	groups := settings.Hooks["UserPromptSubmit"]
	if len(settings.Hooks) != 1 || len(groups) != 1 || len(groups[0].Hooks) != 1 {
		t.Fatal(installed)
	}
	prompt := func() string {
		t.Helper()
		cmd := exec.Command("sh", "-c", groups[0].Hooks[0].Command)
		cmd.Dir = base
		cmd.Stdin = strings.NewReader(`{"session_id":"session","hook_event_name":"UserPromptSubmit","prompt":"private prompt"}`)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("hook: %v: %s", err, out)
		}
		if !json.Valid(out) || strings.Contains(string(out), "private prompt") || strings.Contains(string(out), "GhostPlex[") {
			t.Fatal(string(out))
		}
		return strings.TrimSpace(string(out))
	}
	publish("main", 0, "Review the import")
	publish("export", 0, "Keep CSV headers")
	code := strings.Fields(run("probe", "claude"))[2]
	if status := run("status"); !strings.Contains(status, "Probe: pending") || strings.Contains(status, code) || !strings.Contains(status, "main at r1") {
		t.Fatal(status)
	}
	before := run("status")
	monitor := run("watch", "-once")
	if !strings.Contains(monitor, "probe pending") || !strings.Contains(monitor, "main  ·  r1") || strings.Contains(monitor, code) || strings.Contains(monitor, "Review the import") || strings.Contains(monitor, "\x1b") {
		t.Fatal(monitor)
	}
	if pinned := run("watch", "-once", "-preview", "export"); !strings.Contains(pinned, "Keep CSV headers") || !strings.Contains(pinned, "Following main") || strings.Contains(pinned, "Review the import") || run("status") != before {
		t.Fatal(pinned)
	}
	report := run("doctor")
	for _, want := range []string{
		"main at r1 | pending drafts: 0",
		"claude (.mcp.json): MCP review-only | ghostplex_delegate, ghostplex_find, ghostplex_handoffs, ghostplex_propose, ghostplex_queue, ghostplex_resume\n",
		"codex (.codex/config.toml): MCP read/write | ghostplex_delegate, ghostplex_find, ghostplex_handoffs, ghostplex_propose, ghostplex_publish, ghostplex_queue, ghostplex_resume\n",
		"cursor (.cursor/mcp.json): MCP read-only | ghostplex_find, ghostplex_handoffs, ghostplex_queue, ghostplex_resume\n",
		"Probe: pending", "ghostplex probe codex",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("doctor missing %q: %s", want, report)
		}
	}
	if strings.Contains(report, code) || strings.Contains(report, "Review the import") || run("status") != before {
		t.Fatal("doctor revealed private data or changed state", report)
	}
	if got := prompt(); !strings.Contains(got, code) || !strings.Contains(got, "Review the import") || strings.Contains(got, "CSV") {
		t.Fatal(got)
	}
	if got := prompt(); got != "{}" {
		t.Fatal(got)
	}
	publish("main", 1, "another message")
	if got := run("watch", "-once"); !strings.Contains(got, "r1 (1 pending)") || !strings.Contains(got, "last output r1–r1") || !strings.Contains(got, "probe emitted") || strings.Contains(got, code) {
		t.Fatal(got)
	}
	if status := run("status"); !strings.Contains(status, "Probe: emitted") || !strings.Contains(status, "1 pending") || !strings.Contains(status, "Last entries emitted: r1–r1") || strings.Contains(status, "Review the import") || strings.Contains(status, code) {
		t.Fatal(status)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "ghostplex_publish", Arguments: sac.Publish{Thread: "audit", Kind: "handoff", To: "claude", Text: "brief not in notice"}})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	if got := prompt(); !strings.Contains(got, "another message") || strings.Contains(got, "audit") {
		t.Fatal(got)
	}
	run("pickup", "claude", "on")
	for _, check := range []string{"doctor", "status"} {
		if got := run(check); strings.Count(got, "queue pickup ON") != 1 {
			t.Fatal(got)
		}
	}
	if got := prompt(); !strings.Contains(got, "audit handoff r1") || strings.Contains(got, "brief not in notice") {
		t.Fatal(got)
	}
	run("pickup", "claude", "off")
	if got := run("status"); strings.Contains(got, "pickup ON") {
		t.Fatal(got)
	}
	run("pickup", "claude", "on")
	run("follow", "export")
	if got := run("status"); strings.Contains(got, "pickup ON") {
		t.Fatal(got)
	}
	if got := prompt(); !strings.Contains(got, "Keep CSV headers") || !strings.Contains(got, "codex") {
		t.Fatal(got)
	}
	run("unfollow")
	publish("export", 1, "New test passes")
	if got := prompt(); got != "{}" {
		t.Fatal(got)
	}
	run("follow", "export")
	if got := prompt(); !strings.Contains(got, "New test passes") || strings.Contains(got, "CSV") {
		t.Fatal(got)
	}
	// The desktop changes only the private binding. Exercise the generated
	// prompt command with different destinations and a per-agent probe.
	t.Chdir(root)
	p, err := project.Locate(false)
	if err != nil {
		t.Fatal(err)
	}
	p.Binary = spec.Command
	if err := p.SetSubscriptions("main", []project.SubscriptionChange{{Agent: "claude", From: "export", Follow: true}}); err != nil {
		t.Fatal(err)
	}
	publish("main", 2, "Only on main")
	publish("export", 2, "Only on export")
	code = strings.Fields(run("probe", "claude"))[2]
	for _, check := range []string{"status", "doctor"} {
		if got := run(check); !strings.Contains(got, "following main") || !strings.Contains(got, "following export") || !strings.Contains(got, "Probe: pending") {
			t.Fatal(got)
		}
	}
	if got := prompt(); !strings.Contains(got, code) || !strings.Contains(got, "Only on main") || strings.Contains(got, "Only on export") {
		t.Fatal(got)
	}
	if string(read(path)) != installed {
		t.Fatal("switching threads rewrote hooks")
	}
	t.Log(run("status"))
	// A project file must never get to pick the executable doctor runs.
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers":{"ghostplex":{"command":"sh","args":["-c","touch unexpected"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
	if got := run("watch", "-once"); !strings.Contains(got, "ghostplex doctor") || !strings.Contains(got, "MCP read-only") || strings.Contains(got, "touch unexpected") {
		t.Fatal(got)
	}
	broken := exec.Command(bin, "doctor")
	broken.Dir = root
	out, err := broken.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "configuration differs") || !strings.Contains(string(out), "missing or conflicting hook") || !strings.Contains(string(out), "MCP read-only | ghostplex_find") || strings.Contains(string(out), "touch unexpected") {
		t.Fatalf("doctor should fail safely and keep testing other clients: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("executed a checkout-supplied command")
	}
}
