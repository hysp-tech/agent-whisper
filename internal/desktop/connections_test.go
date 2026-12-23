package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hysp-tech/agent-whisper/internal/project"
)

func TestProjectConnection(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "whisper")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/agent-whisper").CombinedOutput(); err != nil {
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
	if err := os.WriteFile(filepath.Join(s.project.Root, ".codex", "config.toml"), []byte("[mcp_servers.whisper]\ncommand='other'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.previewConnection("codex", "review"); err == nil {
		t.Fatal("replaced unknown server")
	}
	if _, err := s.project.TestConnection(ctx, "codex"); err == nil {
		t.Fatal("tested unknown server")
	}
}
