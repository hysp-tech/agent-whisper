//go:build darwin || linux

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	t.Setenv("CURSOR_API_KEY", "")
	t.Setenv("CURSOR_API_KEY_FILE", "")
	t.Setenv("TRACE", dir)
	t.Setenv("PATH", dir)
	for _, name := range []string{"codex", "claude", "cursor-agent"} {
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
	model, version := c.Models[client], c.Profiles[client].Version
	if version != 0 {
		model = ""
	}
	return request{Action: "chatSend", Client: client, Thread: "main", Token: c.Paths[client], Text: &text, Base: c.latest().ID, Pin: c.Pin, Model: model, ProfileVersion: version}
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
 *cursor-agent) printf '%s' '{"type":"result","subtype":"success","is_error":false,"result":"private refinement","session_id":"not-replayed"}' ;;
 *) printf 'private plan' ;;
esac`)
	ctx := t.Context()
	var history []exchangeText
	for i, step := range []struct{ name, question, model string }{
		{"codex", "private question --flag", "test-model"}, {"codex", "elaborate", ""},
		{"claude", "critique", "sonnet"}, {"cursor", "refine", "auto"},
		{"codex", "revise", ""}, {"cursor", "finish", ""},
	} {
		name := step.name
		r := chatRequest(t, s, name, step.question)
		if i == 0 {
			r.Pin = "pinned goal"
		}
		if step.model != "" {
			r.Model = step.model
		} else if name == "codex" && r.Model != "test-model" || name == "cursor" && r.Model != "auto" {
			t.Fatal("model not restored")
		}
		r.Action = "chatPreview"
		prompt, err := s.chat(ctx, r)
		var preview struct{ History []exchangeText }
		if err != nil || strings.Contains(prompt, "only shared") || !strings.Contains(prompt, "pinned goal") ||
			json.Unmarshal([]byte(strings.TrimPrefix(prompt, chatIdentity)), &preview) != nil || !slices.Equal(preview.History, history) {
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
		answer := map[string]string{"codex": "private plan", "claude": "private critique", "cursor": "private refinement"}[name]
		history = append(history, exchangeText{step.question, answer})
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

func TestCursorChatProfile(t *testing.T) {
	s := chatFixture(t, `test "$HOME" = "$LOGIN_HOME"
test "$CURSOR_CONFIG_DIR" = "${PWD%/*}/.cursor"
test "$CURSOR_DATA_DIR" = "${PWD%/*}/data"
test "$PWD" != "$HOME/workspace"
test "$CURSOR_AGENT_DISABLE_DEBUG_LOG" = 1
/bin/cat "$CURSOR_CONFIG_DIR/cli-config.json" > "$TRACE/policy"
printf '%s' '{"type":"result","subtype":"success","is_error":false,"result":"**hello**"}'`)
	ctx := t.Context()
	t.Setenv("LOGIN_HOME", os.Getenv("HOME"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(os.Getenv("HOME"), ".cursor"))
	t.Setenv("CURSOR_DATA_DIR", filepath.Join(os.Getenv("HOME"), "data"))
	r := chatRequest(t, s, "cursor", "private --force")
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	if c := waitChat(t, s, "completed"); c.latest().Answer != "**hello**" {
		t.Fatal(c.latest())
	}
	cwd := strings.TrimSpace(trace(t, "cwd"))
	args := trace(t, "args")
	want := []string{"--print", "--mode", "ask", "--output-format", "json", "--sandbox", "enabled",
		"--disable-indexing", "--disable-project-configs", "--disable-auto-update", "--workspace", cwd, "--trust"}
	if args != strings.Join(want, "\n")+"\n" || !strings.Contains(trace(t, "stdin"), *r.Text) {
		t.Fatal(args)
	}
	if _, err := os.Stat(filepath.Dir(cwd)); !os.IsNotExist(err) || inside(s.project.Root, cwd) {
		t.Fatal("expected disposable profile outside checkout", cwd, err)
	}
	policy := trace(t, "policy")
	if !json.Valid([]byte(policy)) || !strings.Contains(policy, "Shell(*)") || !strings.Contains(policy, "Read(/**)") || !strings.Contains(policy, "Mcp(*:*)") {
		t.Fatal(policy)
	}
	if path, _ := executable(s.project.Root, "cursor"); path != "" {
		t.Fatal("cursor enabled for dispatch")
	}
}

func TestCursorLocalIsolation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS desktop sandbox")
	}
	s := chatFixture(t, `for file in "$PROJECT_FILE" "$SPACE_FILE" "$HOME/.cursor/mcp.json"; do
  if /bin/cat "$file" >/dev/null 2>&1; then exit 1; fi
  if (echo changed > "$file") 2>/dev/null; then exit 1; fi
done
printf '%s' '{"type":"result","subtype":"success","result":"isolated"}'`)
	t.Setenv("PROJECT_FILE", filepath.Join(s.project.Root, "project.txt"))
	t.Setenv("SPACE_FILE", filepath.Join(s.project.Space, "space.txt"))
	config := filepath.Join(os.Getenv("HOME"), ".cursor", "mcp.json")
	if err := os.Mkdir(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{os.Getenv("PROJECT_FILE"), os.Getenv("SPACE_FILE"), config} {
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.handle(t.Context(), chatRequest(t, s, "cursor", "hello")); err != nil {
		t.Fatal(err)
	}
	waitChat(t, s, "completed")
}

func TestCursorUserHooks(t *testing.T) {
	s := chatFixture(t, `test "$PWD" = "$HOME/workspace"
printf '%s' '{"type":"result","subtype":"success","result":"isolated"}'`)
	dir := filepath.Join(os.Getenv("HOME"), ".cursor")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	r := chatRequest(t, s, "cursor", "private")
	if _, err := s.handle(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if c := waitChat(t, s, "failed"); !strings.Contains(c.latest().Failure, "hooks") {
		t.Fatal(c.latest())
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("TRACE"), "stdin")); !os.IsNotExist(err) {
		t.Fatal("launched despite user hooks")
	}
	t.Setenv("CURSOR_API_KEY", "stub")
	r = chatRequest(t, s, "cursor", "retry")
	if _, err := s.handle(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	waitChat(t, s, "completed")
}

func TestCursorStop(t *testing.T) {
	s := chatFixture(t, `exec /bin/sleep 30`)
	r := chatRequest(t, s, "cursor", "stop me")
	if _, err := s.handle(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	runs := s.runs()
	if len(runs) != 1 || runs[0].Agent != "cursor" || runs[0].Stage != "chat" {
		t.Fatal(runs)
	}
	if err := s.stopRun(runs[0].ID); err != nil {
		t.Fatal(err)
	}
	waitForRun(t, s, "cancelled")
	waitChat(t, s, "cancelled")
}

func TestCursorFailureHints(t *testing.T) {
	for _, tc := range []struct{ diagnostic, want string }{
		{"Error: Authentication required.", "cursor-agent login"},
		{"error: unknown option --example", "Update Cursor CLI"},
		{"[invalid_argument] Invalid model", "cursor-agent models"},
		{"[resource_exhausted]", "usage or rate limit"},
		{"[unavailable]", "connection"},
		{"[invalid_argument] Workspace context exclusion is not allowed for this user, team, or selected model", "workspace exclusion"},
		{"[invalid_argument] other option", "request setting"},
		{"sandbox-exec: failed", "macOS sandbox"},
		{"Unexpected failure", ""},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			s := chatFixture(t, `echo "$DIAGNOSTIC private-details" >&2; exit 1`)
			t.Setenv("DIAGNOSTIC", tc.diagnostic)
			r := chatRequest(t, s, "cursor", "first attempt")
			if _, err := s.handle(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			status := waitForRun(t, s, "failed")
			c := waitChat(t, s, "failed")
			turn := c.latest()
			if turn.Answer != "" || strings.Contains(turn.Failure+status.Message, "private-details") || c.Included != 0 ||
				!strings.Contains(turn.Failure, tc.want) || (turn.Failure == "") != (tc.want == "") {
				t.Fatal(turn, status)
			}
		})
	}
}

func TestCursorDiscovery(t *testing.T) {
	s, _ := fixture(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, name := range []string{"agent", "cursor"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if path := chatExecutable(s.project.Root, "cursor"); path != "" {
		t.Fatal("accepted editor or unrelated agent", path)
	}
	for _, root := range []string{s.project.Root, t.TempDir()} {
		aliasDir := t.TempDir()
		t.Setenv("PATH", aliasDir)
		target := filepath.Join(root, "cursor-agent")
		if err := os.WriteFile(target, []byte("#!/bin/sh\nexit 0"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(aliasDir, "agent")); err != nil {
			t.Fatal(err)
		}
		want, err := filepath.EvalSymlinks(target)
		if err != nil {
			t.Fatal(err)
		}
		if root == s.project.Root {
			want = ""
		}
		if path := chatExecutable(s.project.Root, "cursor"); path != want {
			t.Fatalf("agent alias: got %q, want %q", path, want)
		}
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
	if c.Included != 0 || strings.Contains(c.prompt("", "next", nil, 0), "do not repeat") {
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
