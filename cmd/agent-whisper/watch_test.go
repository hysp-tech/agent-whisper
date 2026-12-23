package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func watchProject(t *testing.T) project.Project {
	t.Helper()
	t.Setenv("AGENT_WHISPER_HOME", filepath.Join(t.TempDir(), "store"))
	t.Chdir(t.TempDir())
	p, err := project.Locate(true)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type frameWriter chan string

func (w frameWriter) Write(data []byte) (int, error) {
	w <- string(data)
	return len(data), nil
}

// Advance the actual refresh loop deterministically, with an independent
// writer between ticks. The monitor must not hold a read lock while idle.
func TestWatchLive(t *testing.T) {
	p := watchProject(t)
	s, err := whisper.Open(p.Space, "claude", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ticks := make(chan time.Time, 1)
	frames := make(frameWriter, 4)
	done := make(chan error, 1)
	go func() { done <- watch(ctx, p, "", true, frames, false, ticks) }()
	expect := func(wants ...string) {
		t.Helper()
		select {
		case frame := <-frames:
			if strings.Contains(frame, "unapproved text") || strings.ContainsAny(frame, "\x1b\r\u202e") || !utf8.ValidString(frame) {
				t.Fatalf("unsafe output: %q", frame)
			}
			for _, want := range wants {
				if !strings.Contains(frame, want) {
					t.Fatalf("missing %q: %s", want, frame)
				}
			}
		case err := <-done:
			t.Fatalf("unexpected exit: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	tick := func() { ticks <- time.Time{} }
	expect("main  ·  r0", "No project connections", "No published entries", "No pending drafts")
	if _, err := p.Connect("claude", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	proposal, err := s.Propose(ctx, whisper.Publish{Thread: "work", Kind: "handoff", To: "codex", Text: "unapproved text"})
	if err != nil {
		t.Fatal(err)
	}
	tick()
	expect("work  ·  r0", "MCP review-only", "Following work · no check yet", "#1  claude → codex", "whisper review ID")
	drafts, err := s.Drafts(ctx, proposal.ID)
	if err != nil || len(drafts) != 1 {
		t.Fatal(err, drafts)
	}
	approved := "approved\n\x1b[2J\r\u202e" + strings.Repeat("界", 100) + "end of long text"
	if _, err := s.Resolve(ctx, drafts[0], &approved); err != nil {
		t.Fatal(err)
	}
	tick()
	expect("work  ·  r1", "claude → codex", `approved\n\x1b[2J\r\u202e`, "界…", "No pending drafts")
	if _, err := s.Propose(ctx, whisper.Publish{Thread: "work", Kind: "decision", Base: 1, Text: "unapproved text"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, whisper.Publish{Thread: "work", Kind: "message", Base: 1, Text: "new work"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Unfollow(); err != nil {
		t.Fatal(err)
	}
	tick()
	expect("main  ·  r0", "MCP only", "No published entries", "work at r1 · stale (now r2)")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Space, "follow.sqlite")); !os.IsNotExist(err) {
		t.Fatal("monitor initialized hook sidecar", err)
	}
}

func TestWatchIdleAndTerminalCleanup(t *testing.T) {
	p := watchProject(t)
	for _, screen := range []bool{false, true} {
		ticks := make(chan time.Time, 2)
		ticks <- time.Time{}
		ticks <- time.Time{}
		close(ticks)
		var out strings.Builder
		if err := watch(t.Context(), p, ".", false, &out, screen, ticks); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if strings.Count(got, "Agent Whisper") != 1 || (!screen && strings.Contains(got, "\x1b")) || (screen && (!strings.HasPrefix(got, "\x1b[?1049h") || !strings.HasSuffix(got, "\x1b[?1049l"))) {
			t.Fatal(got)
		}
	}
}

func TestHandoffMonitor(t *testing.T) {
	bin := buildBinary(t)
	p := watchProject(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, args...).CombinedOutput()
		if err != nil || strings.Contains(string(out), "UNSHARED_TEXT") {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	run("connect", "claude")
	run("follow", "work")
	ctx := t.Context()
	a, err := whisper.Open(p.Space, "claude", false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := whisper.Open(p.Space, "codex", false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for i := range 7 {
		if _, err := a.Publish(ctx, whisper.Publish{Thread: "work", Kind: "handoff", To: "codex", Base: int64(i), Text: "UNSHARED_TEXT excerpt"}); err != nil {
			t.Fatal(err)
		}
	}
	ack := whisper.Publish{Thread: "work", Kind: "ack", HandoffRev: 7, Status: "accepted", Base: 7, Text: "UNSHARED_TEXT draft"}
	if _, err := b.Propose(ctx, ack); err != nil {
		t.Fatal(err)
	}
	if got := run("watch", "-once"); !strings.Contains(got, "ack r7: accepted") || !strings.Contains(got, "all: whisper handoffs work") || strings.Count(got, "pending\n") != 3 || !strings.Contains(got, "MCP read/write    r7 ") {
		t.Fatal(got)
	}
	if got := run("handoffs", "-status", "pending", "-to", "codex"); strings.Count(got, "claude → codex") != 7 {
		t.Fatal(got)
	}
	if got := run("handoffs", "."); !strings.Contains(got, "No matching") {
		t.Fatal(got)
	}
	if _, err := b.Publish(ctx, ack); err != nil {
		t.Fatal(err)
	}
	if got := run("watch", "-once"); !strings.Contains(got, "accepted at r8") || !strings.Contains(got, "stale (now r8)") {
		t.Fatal(got)
	}
	if got := run("handoffs", "-status", "accepted", "work"); !strings.Contains(got, "accepted at r8") || strings.Contains(got, "pending") {
		t.Fatal(got)
	}
}
