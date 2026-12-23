//go:build darwin || linux

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// Exercise the process boundary without calling vendor models or touching a
// real project. The stand-ins record invocation details outside the checkout.
func runtimeFixture(t *testing.T, name, script string) (*session, *whisper.Store, request) {
	t.Helper()
	s, store := fixture(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("TRACE", dir)
	stub := `#!/bin/sh
set -eu
pwd > "$TRACE/cwd"
printf '%s\n' "$@" > "$TRACE/args"
/bin/cat > "$TRACE/stdin"
` + script
	if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.project.Connect(name, project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(t.Context(), whisper.Publish{Thread: "main", Kind: "message", Text: "unrelated context"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(t.Context(), whisper.Publish{Thread: "main", Base: 1, Kind: "handoff", To: name, Text: "Compare these options: A, B. $(never) --not-a-flag"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.shutdown)
	return s, store, request{Thread: "main", Base: 2, DesktopPage: whisper.DesktopPage{HandoffRev: 2}}
}

func trace(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("TRACE"), file))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func authorize(t *testing.T, s *session, r request) *dispatchPlan {
	t.Helper()
	p, err := s.previewRun(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(t.Context(), request{Action: "startRun", Token: p.Token, Code: p.Code}); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitForRun(t *testing.T, s *session, state string) runStatus {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		r := s.runs()[0]
		if r.State != "running" && r.State != "stopping" {
			if r.State != state {
				t.Fatalf("expected %s: %+v", state, r)
			}
			return r
		}
	}
	t.Fatal("run did not finish")
	return runStatus{}
}

func TestDispatchRoundTrip(t *testing.T) {
	s, store, r := runtimeFixture(t, "claude", `if /usr/bin/grep -q 'Read,Glob,Grep' "$TRACE/args"; then
 printf '%s\n' '{"type":"result","subtype":"success","result":"completed\nprivate findings"}'
else
 printf '%s\n' '{"type":"result","subtype":"success","result":"accepted\nI can review"}'
fi`)
	ctx := t.Context()
	v, err := s.snapshot(ctx, request{DesktopPage: whisper.DesktopPage{Board: &whisper.BoardQuery{}}})
	if err != nil || !v.Agents[0].Available || !v.Agents[0].Recent {
		t.Fatal(v, err)
	}
	r.ReadProject = true
	if _, err := s.previewRun(ctx, r); err == nil {
		t.Fatal("project access for pending decision")
	}
	r.ReadProject = false
	p, err := s.previewRun(ctx, r)
	if err != nil || p.Stage != "decision" || p.Code != "" || strings.Contains(p.Prompt, "unrelated") {
		t.Fatal(p, err)
	}
	for _, bad := range []request{{Token: p.Token, Code: "wrong"}, {}} {
		if err := s.startRun(ctx, bad); err == nil {
			t.Fatal("missing confirmation accepted")
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("TRACE"), "cwd")); !os.IsNotExist(err) {
		t.Fatal("ran before approval")
	}
	confirm := request{Token: p.Token, ReadProject: true, Thread: "other", To: "codex"}
	if err := s.startRun(ctx, confirm); err != nil {
		t.Fatal(err)
	}
	if err := s.startRun(ctx, confirm); err == nil {
		t.Fatal("reused approval")
	}
	first := waitForRun(t, s, "drafted")
	args := trace(t, "args")
	if !strings.Contains(args, "--tools\n\n") || !strings.Contains(args, "--strict-mcp-config") || strings.Contains(args, "not-a-flag") || trace(t, "stdin") != p.Prompt || strings.TrimSpace(trace(t, "cwd")) == s.project.Root {
		t.Fatal(args)
	}
	if _, err := s.previewRun(ctx, r); err == nil {
		t.Fatal("competing draft")
	}
	approve := func(id int64, status string) {
		t.Helper()
		drafts, err := store.Drafts(ctx, id)
		if err != nil || len(drafts) != 1 {
			t.Fatal(drafts, err)
		}
		d := drafts[0]
		if d.Status != status || d.Agent != "claude" || d.HandoffRev != 2 || d.Base != r.Base {
			t.Fatal(d)
		}
		if head, err := store.Head(ctx, "main"); err != nil || head != r.Base {
			t.Fatal("auto-published", head, err)
		}
		if _, err := store.Resolve(ctx, d, &d.Text); err != nil {
			t.Fatal(err)
		}
		r.Base++
	}
	approve(first.DraftID, "accepted")
	r.ReadProject = true
	read, err := s.previewRun(ctx, r)
	if err != nil || read.Code == "" || s.startRun(ctx, request{Token: read.Token}) == nil {
		t.Fatal("project read requires a code", err)
	}
	second := authorize(t, s, r)
	result := waitForRun(t, s, "drafted")
	if second.Stage != "work" || !strings.Contains(second.Prompt, "I can review") || strings.TrimSpace(trace(t, "cwd")) != s.project.Root || !strings.Contains(trace(t, "args"), "--restricted") {
		t.Fatal(second)
	}
	if strings.Contains(s.respond(`{"Action":"snapshot","Board":{}}`), "private findings") {
		t.Fatal("leaked private report")
	}
	approve(result.DraftID, "completed")
	r.ReadProject = false
	if _, err := s.previewRun(ctx, r); err == nil {
		t.Fatal("reran completed handoff")
	}
}

func TestDispatchCodex(t *testing.T) {
	s, store, r := runtimeFixture(t, "codex", `printf 'declined\nNot enough context\n'`)
	authorize(t, s, r)
	result := waitForRun(t, s, "drafted")
	args := trace(t, "args")
	for _, part := range []string{"--ephemeral", "--ignore-user-config", "--sandbox\nread-only", "--disable\nhooks", "--disable\nshell_tool", "--disable\napps"} {
		if !strings.Contains(args, part) {
			t.Fatal(args)
		}
	}
	d, err := store.Drafts(t.Context(), result.DraftID)
	if err != nil || len(d) != 1 || d[0].Status != "declined" || d[0].Agent != "codex" {
		t.Fatal(d, err)
	}
}

func TestDispatchRevalidation(t *testing.T) {
	for _, change := range []string{"expired", "cancelled", "disconnected", "new revision", "replaced executable", "local binary", "manual"} {
		t.Run(change, func(t *testing.T) {
			s, store, r := runtimeFixture(t, "codex", "exit 1")
			ctx := t.Context()
			p, err := s.previewRun(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "expired":
				p.expires = time.Now().Add(-time.Minute)
			case "cancelled":
				_, err = s.handle(ctx, request{Action: "cancelRunPreview"})
			case "disconnected":
				err = os.Remove(filepath.Join(s.project.Root, ".codex", "config.toml"))
			case "new revision":
				_, err = store.Publish(ctx, whisper.Publish{Thread: "main", Base: 2, Kind: "message", Text: "new instructions"})
			case "replaced executable":
				err = os.WriteFile(p.Path, []byte("#!/bin/sh\nexit 0\n"), 0700)
			case "local binary":
				err = os.Rename(p.Path, filepath.Join(s.project.Root, "codex"))
				t.Setenv("PATH", s.project.Root)
				if _, info := executable(s.project.Root, "codex"); info != nil {
					t.Fatal("project executable accepted")
				}
			case "manual":
				if _, ok := runtimeFor("cursor", false); ok {
					t.Fatal("unsupported runtime")
				}
				if _, ok := runtimeFor("codex", true); ok {
					t.Fatal("unsupported scope")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			err = s.startRun(ctx, request{Code: p.Code, Token: p.Token})
			if err == nil || (change == "new revision" && !errors.Is(err, whisper.ErrConflict)) {
				t.Fatal(err)
			}
		})
	}
}

func TestDispatchWhileActive(t *testing.T) {
	for _, change := range []string{"stop", "close", "new revision", "new draft"} {
		t.Run(change, func(t *testing.T) {
			s, store, r := runtimeFixture(t, "codex", `while ! test -f "$TRACE/release"; do /bin/sleep 0.02; done
printf 'accepted\nok\n'`)
			ctx := t.Context()
			authorize(t, s, r)
			for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(os.Getenv("TRACE"), "stdin")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("stub never started")
				}
			}
			v, err := s.snapshot(ctx, r)
			if err != nil || len(v.Runs) != 1 || v.Runs[0].State != "running" {
				t.Fatal(v.Runs, err)
			}
			if _, err := s.previewRun(ctx, r); err == nil {
				t.Fatal("duplicate run")
			}
			other := &session{project: s.project}
			defer other.shutdown()
			p, err := other.previewRun(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			if err := other.startRun(ctx, request{Token: p.Token, Code: p.Code}); err == nil {
				t.Fatal("duplicate dashboard run")
			}
			want := int64(0)
			switch change {
			case "close":
				s.shutdown()
			case "stop":
				if err := s.stopRun("wrong id"); err == nil {
					t.Fatal("unbound cancellation")
				}
				if err := s.stopRun(v.Runs[0].ID); err != nil {
					t.Fatal(err)
				}
				waitForRun(t, s, "cancelled")
			default:
				if change == "new revision" {
					_, err = store.Publish(ctx, whisper.Publish{Thread: "main", Base: 2, Kind: "message", Text: "new"})
				} else {
					want = 1
					_, err = writer(t, s.project.Space, "codex").Propose(ctx, whisper.Publish{Thread: "main", Base: 2, Kind: "ack", Status: "accepted", HandoffRev: 2, Text: "other draft"})
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(os.Getenv("TRACE"), "release"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				waitForRun(t, s, "failed")
			}
			if n, err := store.DraftCount(ctx); err != nil || n != want {
				t.Fatal(n, err)
			}
		})
	}
}

func TestDispatchRejectsBadOutput(t *testing.T) {
	for _, script := range []string{`echo 'private diagnostic' >&2; exit 1`, `printf 'completed\ntoo soon'`, `echo 'accepted'`, `printf 'accepted\n%05000d' 1`, `printf 'accepted\n%0140000d' 1`} {
		s, store, r := runtimeFixture(t, "codex", script)
		authorize(t, s, r)
		got := waitForRun(t, s, "failed")
		if strings.Contains(got.Message, "private diagnostic") {
			t.Fatal(got)
		}
		if n, err := store.DraftCount(t.Context()); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
}
