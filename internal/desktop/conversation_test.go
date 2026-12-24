//go:build darwin || linux

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hysp-tech/ghostplex/internal/sac"
)

func chatFixture(t *testing.T, script string) *session {
	t.Helper()
	s, store := fixture(t)
	if _, err := store.Publish(t.Context(), sac.Publish{Thread: "main", Kind: "message", Text: "only shared"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("TRACE", dir)
	t.Setenv("PATH", dir)
	for _, name := range []string{"codex", "claude"} {
		stub := `#!/bin/sh
set -eu
pwd > "$TRACE/cwd"
printf '%s\n' "$@" > "$TRACE/args"
/bin/cat > "$TRACE/stdin"
` + script
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(s.shutdown)
	return s
}

func chatRequest(t *testing.T, s *session, client, text string) request {
	t.Helper()
	v, err := s.snapshot(t.Context(), request{Private: true, Thread: "main"})
	if err != nil {
		t.Fatal(err)
	}
	c := v.Conversation
	return request{Action: "chatSend", Client: client, Thread: "main", Token: c.Paths[client], Text: &text, Base: c.latest().ID, Pin: c.Pin, Model: c.Models[client]}
}

func waitChat(t *testing.T, s *session, want string) *conversation {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		c, err := s.conversation(t.Context(), "main", 0)
		if err != nil {
			t.Fatal(err)
		}
		if c.latest().State == want {
			return c
		}
	}
	t.Fatal("timeout waiting for "+want, s.runs())
	return nil
}

func TestConversationSwitchAndReopen(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *claude) printf '%s' '{"type":"result","subtype":"success","result":"private critique"}' ;;
 *) printf 'private plan' ;;
esac`)
	ctx := t.Context()
	for i, name := range []string{"codex", "codex", "claude", "codex"} {
		r := chatRequest(t, s, name, []string{"private question --flag", "elaborate", "critique", "revise"}[i])
		if i == 0 {
			r.Model = "test-model"
			r.Pin = "pinned goal"
		}
		if i == 2 {
			r.Model = "sonnet"
		}
		if i == 3 && r.Model != "test-model" {
			t.Fatal("model not restored")
		}
		r.Action = "chatPreview"
		prompt, err := s.chat(ctx, r)
		if err != nil || strings.Contains(prompt, "only shared") || !strings.Contains(prompt, "pinned goal") || strings.Count(prompt, "private plan") != min(i, 2) || strings.Contains(prompt, "private critique") != (i == 3) {
			t.Fatal(prompt, err)
		}
		if i == 0 {
			for _, file := range []string{filepath.Join(s.project.Space, chatFile), filepath.Join(os.Getenv("TRACE"), "stdin")} {
				if _, err := os.Stat(file); !os.IsNotExist(err) {
					t.Fatal("preview side effect", file)
				}
			}
		}
		r.Action = "chatSend"
		if _, err := s.handle(ctx, r); err != nil {
			t.Fatal(err)
		}
		c := waitChat(t, s, "completed")
		if len(c.Turns) != i+1 || c.Included != i+1 || c.latest().Harness != name || c.latest().Question != *r.Text || c.latest().Model != r.Model {
			t.Fatal(c)
		}
		if trace(t, "stdin") != prompt || strings.TrimSpace(trace(t, "cwd")) == s.project.Root {
			t.Fatal("wrong input or directory")
		}
		args := trace(t, "args")
		if !strings.Contains(args, "--model\n"+r.Model+"\n") || strings.Contains(args, "--flag") || name == "claude" && !strings.Contains(args, "--tools\n\n") || name == "codex" && (!strings.Contains(args, "--no-read-memories\n") || !strings.HasSuffix(args, "\n-\n")) {
			t.Fatal(args)
		}
		if _, err := s.handle(ctx, r); err == nil {
			t.Fatal("stale send accepted")
		}
		s.shutdown()
		s = &session{project: s.project}
		t.Cleanup(s.shutdown)
	}
	v, err := s.snapshot(ctx, request{Thread: "main"})
	if err != nil || v.Conversation != nil || v.Head != 1 || v.Pending != 0 || len(v.Agents) != 0 || strings.Contains(s.respond(`{"Action":"snapshot"}`), "private plan") {
		t.Fatal("private data in shared view", err)
	}
	other, err := s.conversation(ctx, "different", 0)
	if err != nil || len(other.Turns) != 0 || other.Pin != "" {
		t.Fatal("thread leak", err)
	}
	if info, err := os.Stat(filepath.Join(s.project.Space, chatFile)); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("not private", err)
	}
}

func TestChatStopAndIsolation(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *claude) printf '%s' '{"type":"result","subtype":"success","result":"retried"}' ;;
 *) /bin/sleep 30 ;;
esac`)
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "do not repeat")
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	other := &session{project: s.project}
	defer other.shutdown()
	waitChat(t, other, "running")
	duplicate := chatRequest(t, other, "claude", "interrupt")
	if _, err := other.handle(ctx, duplicate); err == nil {
		t.Fatal("concurrent turn")
	}
	r.Thread = "other"
	if _, err := other.handle(ctx, r); err == nil {
		t.Fatal("concurrent CLI")
	}
	if err := s.stopRun(s.runs()[0].ID); err != nil {
		t.Fatal(err)
	}
	waitForRun(t, s, "cancelled")
	c := waitChat(t, other, "cancelled")
	if c.Included != 0 || strings.Contains(c.prompt("", "next", nil), "do not repeat") {
		t.Fatal("replayed cancelled request")
	}
	retry := chatRequest(t, other, "claude", c.latest().Question)
	if _, err := other.handle(ctx, retry); err != nil {
		t.Fatal(err)
	}
	c = waitChat(t, other, "completed")
	if len(c.Turns) != 2 || c.Included != 1 || c.latest().Answer != "retried" || strings.Count(trace(t, "stdin"), "do not repeat") != 1 {
		t.Fatal("retry did not use just the restored message")
	}
}

func TestChatValidationFailureAndRecovery(t *testing.T) {
	s := chatFixture(t, `echo 'vendor diagnostics' >&2; exit 1`)
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "private")
	for _, mutate := range []func(*request){
		func(x *request) { x.Client = "cursor" }, func(x *request) { x.Token = "different" }, func(x *request) { x.Thread = "../x" },
		func(x *request) { x.Model = "--exec" }, func(x *request) { x.Model = "bad model" }, func(x *request) { x.ReadProject = true },
		func(x *request) { x.Text = nil }, func(x *request) { x.Pin = strings.Repeat("p", 4097) },
	} {
		bad := r
		mutate(&bad)
		if _, err := s.handle(ctx, bad); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	status := waitForRun(t, s, "failed")
	if strings.Contains(status.Message, "diagnostics") {
		t.Fatal(status)
	}
	waitChat(t, s, "failed")
	// Simulate a crash after writing the question but before saving the answer.
	db, _, err := s.beginChat(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	c := waitChat(t, s, "interrupted")
	if c.Included != 0 || !c.Omitted {
		t.Fatal(c)
	}
}

func TestChatPaginationAndBoundedContext(t *testing.T) {
	s := chatFixture(t, "exit 1")
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "oldest")
	r.Model = "remember-me"
	db, _, err := s.beginChat(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for range chatPageSize {
		_, err = db.Exec(`INSERT INTO turns(thread,harness,model,pin,question,answer,state,started) VALUES('main','claude','','','new',?,'completed','')`, strings.Repeat("a", 110<<10))
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.conversation(ctx, "main", 0)
	if err != nil || !c.More || c.Models["codex"] != r.Model || len(c.Turns) != chatPageSize || c.Included != 1 || !c.Omitted {
		t.Fatal(err)
	}
	older, err := s.conversation(ctx, "main", c.Turns[0].ID)
	if err != nil || older.More || len(older.Turns) != 1 || older.latest().Question != "oldest" {
		t.Fatal(err)
	}
}
