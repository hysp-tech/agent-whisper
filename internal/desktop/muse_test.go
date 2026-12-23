package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func TestMuseAppHandoff(t *testing.T) {
	s, store := fixture(t)
	ctx := t.Context()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	toggle := func(on bool) {
		t.Helper()
		if _, err := s.handle(ctx, request{Action: "setMuseApp", Enabled: on}); err != nil {
			t.Fatal(err)
		}
	}
	assign := request{Thread: "main", To: "muse", Objective: "Compare two options"}
	if _, err := s.assign(ctx, assign); err == nil {
		t.Fatal("assigned without opt-in")
	}
	toggle(true)
	v, err := s.snapshot(ctx, request{})
	if err != nil || !v.MuseApp || len(v.Agents) != 1 {
		t.Fatal(v, err)
	}
	a := v.Agents[0]
	if a.Name != "muse" || !a.CanAssign || a.MCP != "" || a.CanFollow || a.ProjectDrafts || a.Supported || a.Available {
		t.Fatal(a)
	}
	if _, err := s.project.TestConnection(ctx, "muse"); err == nil {
		t.Fatal("manual recipient tested as MCP")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "muse")); !os.IsNotExist(err) {
		t.Fatal("app touched Muse Code profile")
	}
	approve := func(id int64, agent string) {
		t.Helper()
		r, err := s.inspect(ctx, id)
		if err != nil || r.Draft.Agent != agent {
			t.Fatal(r, err)
		}
		if agent == "muse" && !strings.HasPrefix(r.Draft.Text, "[Manually relayed from Muse] ") {
			t.Fatal(r.Draft)
		}
		p, err := s.handle(ctx, request{Action: "preview", Token: r.Token})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.handle(ctx, request{Action: "publish", Token: p.(review).Token}); err != nil {
			t.Fatal(err)
		}
	}
	draft, err := s.assign(ctx, assign)
	if err != nil {
		t.Fatal(err)
	}
	approve(draft.ID, "user")
	reason := "I can compare these options."
	reply := request{Action: "museReply", Thread: "main", Base: 1, Status: "accepted", Text: &reason, DesktopPage: whisper.DesktopPage{HandoffRev: 1}}
	reject := func(r request) {
		t.Helper()
		if _, err := s.handle(ctx, r); err == nil {
			t.Fatal("invalid reply accepted", r)
		}
	}
	toggle(false)
	reject(reply)
	toggle(true)
	if _, err := store.Publish(ctx, whisper.Publish{Thread: "other", Kind: "handoff", To: "codex", Text: "Not for Muse"}); err != nil {
		t.Fatal(err)
	}
	wrong := reply
	wrong.Thread = "other"
	wrong.To = "codex"
	reject(wrong)
	early := reply
	early.Status = "completed"
	reject(early)
	for _, body := range []string{" ", strings.Repeat("x", 4096)} {
		bad := reply
		bad.Text = &body
		reject(bad)
	}
	for _, status := range []string{"accepted", "completed"} {
		reply.Status = status
		result, err := s.handle(ctx, reply)
		if err != nil {
			t.Fatal(err)
		}
		reject(reply)
		if head, err := store.Head(ctx, "main"); err != nil || head != reply.Base {
			t.Fatal("unreviewed post", head, err)
		}
		approve(result.(whisper.Proposal).ID, "muse")
		reject(reply)
		reply.Base++
	}
	reject(reply)
	if s.project.LastCall("muse", project.ReviewOnly) != "" {
		t.Fatal("manual reply marked as MCP")
	}
}

func TestMuseGlobalApproval(t *testing.T) {
	s, _ := fixture(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	plan, err := s.previewConnection("muse", "review")
	if err != nil || plan.Confirmation != "apply global" {
		t.Fatal(plan, err)
	}
	if _, err := s.applyConnection(t.Context(), plan.Token, ""); err == nil || s.project.DashboardGlobal("muse") != "" {
		t.Fatal("global approval bypass")
	}
}
