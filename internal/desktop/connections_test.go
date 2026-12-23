package desktop

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hysp-tech/ghostplex/internal/project"
)

func TestProjectConnection(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ghostplex")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/ghostplex").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	s, _ := fixture(t)
	s.project.Binary = bin
	ctx := t.Context()
	for _, client := range []string{"unknown", "codex"} {
		if _, err := s.project.TestConnection(ctx, client); err == nil {
			t.Fatal("unconfigured test", client)
		}
	}
	if _, err := s.previewConnection("codex", "write"); err == nil {
		t.Fatal("allowed direct publishing")
	}
	preview := func() *connectionPreview {
		t.Helper()
		p, err := s.previewConnection("codex", "review")
		if err != nil || p.Confirmation != "" {
			t.Fatal(p, err)
		}
		return p
	}
	expired := preview()
	expired.expires = time.Now().Add(-time.Minute)
	if _, err := s.applyConnection(ctx, expired.Token, ""); err == nil {
		t.Fatal("expired preview")
	}
	cancelled := preview()
	s.handle(ctx, request{Action: "cancelConnection"})
	if _, err := s.applyConnection(ctx, cancelled.Token, ""); err == nil {
		t.Fatal("cancelled preview")
	}
	plan := preview()
	if _, err := os.Stat(filepath.Join(s.project.Root, ".codex")); !os.IsNotExist(err) {
		t.Fatal("preview edited files")
	}
	if _, err := s.applyConnection(ctx, plan.Token, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyConnection(ctx, plan.Token, ""); err == nil {
		t.Fatal("replayed preview")
	}
	tools, err := s.project.TestConnection(ctx, "codex")
	if err != nil || len(tools) != 6 {
		t.Fatal(tools, err)
	}
	v, err := s.snapshot(ctx, request{})
	if err != nil || len(v.Agents) != 1 || v.Agents[0].MCP != project.ReviewOnly || v.Agents[0].LastCall != "" || v.Agents[0].Thread != "" {
		t.Fatal(v.Agents, err)
	}
	if _, err := s.previewConnection("codex", "read"); err == nil {
		t.Fatal("replaced existing project role")
	}
	if _, err := s.project.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.project.Root, ".codex", "hooks.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyConnection(ctx, preview().Token, ""); err != nil {
		t.Fatal(err)
	}
	v, err = s.snapshot(ctx, request{})
	if err != nil || v.Agents[0].HookMissing || v.Agents[0].Thread != "work" {
		t.Fatal(v.Agents, err)
	}
	if err := os.WriteFile(filepath.Join(s.project.Root, ".codex", "config.toml"), []byte("[mcp_servers.ghostplex]\ncommand='other'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.previewConnection("codex", "review"); err == nil {
		t.Fatal("replaced unknown server")
	}
	if _, err := s.project.TestConnection(ctx, "codex"); err == nil {
		t.Fatal("tested unknown server")
	}
}

func TestProjectDoctor(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ghostplex")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/ghostplex").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	s, _ := fixture(t)
	s.project.Binary = bin
	ctx := t.Context()
	preview := func() *connectionPreview {
		t.Helper()
		data, err := s.handle(ctx, request{Action: "previewDoctor"})
		if err != nil {
			t.Fatal(err)
		}
		return data.(*connectionPreview)
	}
	if p := preview(); p.Token != "" || s.connection != nil {
		t.Fatal("offered to connect absent clients")
	}
	old := s.project
	old.Binary = filepath.Join(t.TempDir(), "whisper")
	if _, err := old.Connect("claude", project.Writer, false); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Connect("gemini", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".mcp.json", ".gemini/settings.json"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Replace(data, []byte(`"ghostplex":`), []byte(`"whisper":`), 1), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(".cursor", 0700); err != nil {
		t.Fatal(err)
	}
	const custom = `{"mcpServers":{"ghostplex":{"command":"private-custom-command"}}}`
	if err := os.WriteFile(".cursor/mcp.json", []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	p := preview()
	if p.Token == "" || p.Confirmation != "" || !strings.Contains(p.Preview, "settings.local.json") || strings.Contains(p.Preview, "private-custom-command") {
		t.Fatal(p)
	}
	s.handle(ctx, request{Action: "cancelConnection"})
	if _, err := s.applyConnection(ctx, p.Token, ""); err == nil {
		t.Fatal("applied cancelled preview")
	}
	p = preview()
	report, err := s.applyConnection(ctx, p.Token, "")
	if err != nil || !strings.Contains(report, "following work") || !strings.Contains(report, "ghostplex_publish") || strings.Contains(report, "cursor") {
		t.Fatal(report, err)
	}
	if _, err := s.applyConnection(ctx, p.Token, ""); err == nil {
		t.Fatal("replayed preview")
	}
	if b, err := os.ReadFile(".cursor/mcp.json"); err != nil || string(b) != custom {
		t.Fatal("changed custom settings")
	}
	if err := os.Remove(".claude/settings.local.json"); err != nil {
		t.Fatal(err)
	}
	p = preview()
	if p.Token == "" || strings.Contains(p.Preview, ".mcp.json") {
		t.Fatal("expected hook-only repair", p)
	}
	if _, err := s.applyConnection(ctx, p.Token, ""); err != nil {
		t.Fatal(err)
	}
	p = preview()
	if p.Token != "" {
		t.Fatal("repairs not idempotent", p)
	}
	for _, c := range p.Checks {
		want := map[string]string{"claude": "Verified", "codex": "Not connected", "cursor": "Review", "gemini": "Verified"}
		if c.Status != want[c.Name] || (c.Name == "claude" && !strings.Contains(c.Detail, "7 local tools")) || (c.Name == "gemini" && !strings.Contains(c.Detail, "6 local tools")) {
			t.Fatal(c)
		}
	}
}
