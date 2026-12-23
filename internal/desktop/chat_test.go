//go:build darwin

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func TestChatSetup(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "whisper")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/agent-whisper").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	s, store := fixture(t)
	ctx := t.Context()
	path := filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"unrelated":"private-setting"}`)
	if _, err := s.previewConnection("desktop", "write"); err == nil {
		t.Fatal("accepted writer")
	}
	raw := s.respond(`{"Action":"previewConnection","Client":"desktop","Mode":"review"}`)
	if strings.Contains(raw, "private-setting") || !strings.Contains(raw, "apply global") || s.connection == nil {
		t.Fatal(raw)
	}
	apply := request{Action: "applyConnection", Token: s.connection.Token, Code: "apply"}
	if _, err := s.handle(ctx, apply); err == nil {
		t.Fatal("missing global approval")
	}
	apply.Code = "apply global"
	if _, err := s.handle(ctx, apply); err == nil {
		t.Fatal("replayed preview")
	}
	plan, err := s.previewConnection("desktop", "review")
	if err != nil {
		t.Fatal(err)
	}
	apply.Token = plan.Token
	write(`{"changed":true}`)
	if _, err := s.handle(ctx, apply); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	if s.project.DashboardGlobal("desktop") != "" {
		t.Fatal("enabled without approval")
	}
	// Use the built server for the post-approval stdio verification, not the test binary.
	s.project.Binary = bin
	connect := func(mode, confirmation string) {
		t.Helper()
		plan, err := s.previewConnection("desktop", mode)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Confirmation != confirmation {
			t.Fatalf("%s: unexpected confirmation %q", mode, plan.Confirmation)
		}
		if _, err := s.handle(ctx, request{Action: "applyConnection", Token: plan.Token, Code: plan.Confirmation}); err != nil {
			t.Fatal(err)
		}
	}
	connect("review", "apply global")
	connect("review", "")
	tools, err := s.project.TestConnection(ctx, "desktop")
	if err != nil || len(tools) != 6 {
		t.Fatal(tools, err)
	}
	v, err := s.snapshot(ctx, request{})
	if err != nil || len(v.Agents) != 1 || !v.Agents[0].CanAssign || v.Agents[0].CanFollow || v.Agents[0].Available || v.Agents[0].ProjectDrafts {
		t.Fatal(v.Agents, err)
	}
	assign := request{Thread: "chat", To: "claude", Objective: "Discuss options"}
	if _, err := s.assign(ctx, assign); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, whisper.Publish{Thread: "main", Kind: "handoff", To: "claude", Text: "Consider options"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.plan(ctx, request{Thread: "main", Base: 1, DesktopPage: whisper.DesktopPage{HandoffRev: 1}}); err == nil || !strings.Contains(err.Error(), "project connection") {
		t.Fatal("Chat enabled dispatch", err)
	}
	if _, err := s.project.Connect("claude", project.Reader, false); err != nil {
		t.Fatal(err)
	}
	v, err = s.snapshot(ctx, request{})
	if err != nil || len(v.Agents) != 1 || !v.Agents[0].CanAssign || v.Agents[0].ProjectDrafts {
		t.Fatal(v.Agents, err)
	}
	connect("read", "")
	connect("read", "")
	if _, err := s.assign(ctx, assign); err == nil {
		t.Fatal("assignment after downgrade")
	}
	connect("review", "apply global")
	write(`{}`)
	if _, err := s.project.TestConnection(ctx, "desktop"); err == nil {
		t.Fatal("stale global connection tested")
	}
	if _, err := s.assign(ctx, assign); err == nil {
		t.Fatal("assignment after disconnect")
	}
}
