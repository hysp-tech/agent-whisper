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

	"github.com/hysp-tech/agent-whisper/internal/project"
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
	t.Setenv("AGENT_WHISPER_HOME", filepath.Join(home, "private"))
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
	for _, text := range []string{"AUTO-PUBLISH", "MCP review-only | whisper_delegate, whisper_find, whisper_handoffs, whisper_propose, whisper_queue, whisper_resume", "MCP read-only | whisper_find, whisper_handoffs, whisper_queue, whisper_resume", "automatic marked checkpoints ON"} {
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
	marker := regexp.MustCompile(`Whisper\[[A-Z0-9]+\]: `).FindString(event("UserPromptSubmit", ""))
	if marker == "" || !strings.Contains(event("Stop", marker+"finished test"), "revision 1") {
		t.Fatal("no auto checkpoint")
	}
	// A pending marker must not override a subsequent permission downgrade.
	marker = regexp.MustCompile(`Whisper\[[A-Z0-9]+\]: `).FindString(event("UserPromptSubmit", ""))
	const config = ".codex/config.toml"
	writer := read(config)
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Connect("codex", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if marker == "" || strings.TrimSpace(event("Stop", marker+"should not publish")) != "{}" || strings.Contains(event("UserPromptSubmit", ""), "Whisper[") {
		t.Fatal("auto checkpoint remained active after downgrade")
	}
	if report, err := p.Doctor(t.Context()); err == nil || !strings.Contains(report, "matching writer settings") {
		t.Fatal(report, err)
	}
	if err := os.WriteFile(config, []byte(writer), 0600); err != nil {
		t.Fatal(err)
	}
	before := read(".codex/hooks.json")
	if out := run("codex\nreceive\napply\n"); !strings.Contains(out, "Keep queue pickup") || strings.Contains(out, "AUTO-PUBLISH") || strings.Contains(event("UserPromptSubmit", ""), "Whisper[") || strings.TrimSpace(event("Stop", marker+"again")) != "{}" {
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
		if out := run("desktop\napply\n"); read(path) != untouched || !strings.Contains(out, "GLOBAL:") {
			t.Fatal(out)
		}
		if out := run("codex desktop\nauto\napply global\n"); read(path) != untouched || !strings.Contains(out, "apply auto global") {
			t.Fatal(out)
		}
		if out := run("desktop\napply global\n"); !strings.Contains(read(path), "not-for-output") || strings.Contains(out, "not-for-output") || !strings.Contains(out, "MCP read-only | whisper_find, whisper_handoffs, whisper_queue, whisper_resume") {
			t.Fatal(out)
		}
	}
}
