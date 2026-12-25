package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// These are fresh, one-shot clients, not connections to existing chats.
// Adapters own the command line; no field in a handoff or project config can
// supply a command, flag, working directory or path to an executable.
type adapter struct {
	debug       *chatTrace
	search      *webSearch
	args        []string
	unwrap      func([]byte) (string, error)
	prepareTemp func(*exec.Cmd) error
	failureHint func([]byte) chatHint
}

var invalidReply = errors.New("Unexpected agent response. No draft saved.")

func claudeArgs(tools, format string) []string {
	return []string{
		"--print", "--safe-mode", "--restricted", "--strict-mcp-config", "--no-session-persistence",
		"--permission-mode", "dontAsk", "--tools", tools, "--output-format", format,
	}
}

func runtimeFor(name string, readProject bool) (adapter, bool) {
	switch name {
	case "claude":
		tools := ""
		if readProject {
			tools = "Read,Glob,Grep"
		}
		return adapter{args: claudeArgs(tools, "json"), unwrap: resultText}, true
	case "codex":
		if readProject {
			return adapter{}, false
		}
		return adapter{args: codexArgs(false), unwrap: func(b []byte) (string, error) { return string(b), nil }}, true
	}
	return adapter{}, false
}

func codexArgs(web bool) []string {
	args := []string{"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"--sandbox", "read-only", "--no-subagents", "--disable", "shell_tool", "--disable", "unified_exec",
		"--disable", "apps", "--disable", "hooks"}
	if web {
		args = append(args, "--web-search", "live", "--json")
	} else {
		args = append(args, "-c", `web_search="disabled"`)
	}
	return append(args, "--color", "never", "-")
}

var chatModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

func (s *session) chatAdapter(name string, profile harnessProfile, tools toolPolicy) (adapter, error) {
	if err := tools.check(name); err != nil {
		return adapter{}, err
	}
	a, ok := runtimeFor(name, false)
	if name == "cursor" {
		// Private chat only. Cursor can reject workspace exclusion and tool
		// filters at the provider even when the installed CLI accepts them.
		// Isolate locally on the first attempt; never retry with broader access.
		a = adapter{args: []string{
			"--print", "--mode", "ask", "--output-format", "json", "--sandbox", "enabled",
			"--disable-indexing", "--disable-project-configs", "--disable-auto-update",
		}, unwrap: resultText, prepareTemp: s.prepareCursor, failureHint: cursorFailure}
	} else if !ok {
		return adapter{}, errors.New("choose Codex CLI, Claude Code or Cursor CLI")
	}
	options, err := profile.options(name)
	if err != nil {
		return adapter{}, err
	}
	pos := len(a.args)
	if name == "codex" {
		a.failureHint = func(stderr []byte) chatHint {
			if modelUnavailable(strings.ToLower(string(stderr))) {
				return codexModelHint
			}
			return ""
		}
		if tools.Web {
			a.search = &webSearch{activity: "unreported"}
			a.args, a.unwrap = codexArgs(true), a.search.decode
		}
		pos = len(a.args) - 1 // Keep the stdin marker last.
		options = append(options, "--no-read-memories")
	}
	a.args = slices.Insert(a.args, pos, options...)
	return a, nil
}

// Cursor and Claude both wrap the final answer in a JSON result event.
func resultText(data []byte) (string, error) {
	var result struct {
		Type, Subtype, Result string
		Failed                bool `json:"is_error"`
	}
	if json.Unmarshal(data, &result) != nil || result.Type != "result" || result.Subtype != "success" || result.Failed {
		return "", invalidReply
	}
	return result.Result, nil
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Discovery is passive. Reject checkout-local and relative PATH entries;
// resolve symlinks before showing the user what would actually run.
func executable(root, name string) (string, os.FileInfo) {
	if _, ok := runtimeFor(name, false); !ok {
		return "", nil
	}
	return lookupExecutable(root, name)
}

func chatExecutable(root, name string) string {
	if name == "cursor" {
		// The installer links both names to cursor-agent. Never launch the
		// editor (cursor) or an unrelated executable called agent.
		for _, alias := range []string{"cursor-agent", "agent"} {
			if path, _ := lookupExecutable(root, alias); filepath.Base(path) == "cursor-agent" {
				return path
			}
		}
		return ""
	}
	path, _ := executable(root, name)
	return path
}

func lookupExecutable(root, name string) (string, os.FileInfo) {
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) || inside(root, path) {
		return "", nil
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || inside(root, path) {
		return "", nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	return path, info
}

// Ask mode alone permits reads. Use a disposable profile, separate from the
// empty workspace, with explicit denials for file, shell, web and MCP access.
func (s *session) prepareCursor(cmd *exec.Cmd) error {
	const policy = `{
		"version":1, "editor":{"vimMode":false}, "approvalMode":"allowlist",
		"sandbox":{"mode":"enabled","readBoundary":"workspace"},
		"permissions":{"allow":[],"deny":["Read(**)","Read(/**)","Write(**)","Write(/**)","Shell(*)","WebFetch(*)","Mcp(*:*)"]}
	}`
	temp := cmd.Dir
	profile := filepath.Join(temp, ".cursor")
	if err := os.Mkdir(profile, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(profile, "cli-config.json"), []byte(policy), 0600); err != nil {
		return err
	}
	cmd.Dir = filepath.Join(temp, "workspace")
	if err := os.Mkdir(cmd.Dir, 0700); err != nil {
		return err
	}
	// Headless Cursor requires workspace trust. Only grant it to this new
	// directory, never the user's project or a path supplied by a request.
	cmd.Args = append(cmd.Args, "--workspace", cmd.Dir, "--trust")
	// Cursor's interactive login depends on HOME even with private settings
	// and data paths. Let Cursor use it directly; never copy credentials.
	cmd.Env = append(cmd.Environ(), "CURSOR_CONFIG_DIR="+profile,
		"CURSOR_DATA_DIR="+filepath.Join(temp, "data"), "CURSOR_AGENT_DISABLE_DEBUG_LOG=1")
	home, err := os.UserHomeDir()
	if os.Getenv("CURSOR_API_KEY") != "" || os.Getenv("CURSOR_API_KEY_FILE") != "" {
		// Environment authentication doesn't need the normal home.
		cmd.Env = append(cmd.Env, "HOME="+temp)
	} else {
		// User hooks can receive prompts outside the tool permission system.
		if err != nil || !filepath.IsAbs(home) {
			return chatHint("Cursor CLI needs a home directory to find your sign-in.")
		}
		if _, err := os.Lstat(filepath.Join(home, ".cursor", "hooks.json")); !os.IsNotExist(err) {
			return chatHint("Private chat can’t isolate Cursor user hooks. Choose another CLI or use Cursor API key authentication from Terminal.")
		}
	}
	if runtime.GOOS == "darwin" {
		return s.sandboxCursor(cmd, home)
	}
	return nil
}

// Cursor can discover global MCP servers and skills independently of
// CURSOR_CONFIG_DIR. Restrict the CLI itself, not just its tools. Pass
// physical paths as parameters, never as sandbox source text.
func (s *session) sandboxCursor(cmd *exec.Cmd, home string) error {
	home, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return chatHint("GhostPlex couldn’t isolate Cursor’s home directory. Choose another CLI.")
	}
	const profile = `(version 1)
(allow default)
(deny file-read* file-write* (with no-log)
  (subpath (param "PROJECT"))
  (subpath (param "SPACE"))
  (subpath (string-append (param "USERHOME") "/.cursor"))
  (subpath (string-append (param "USERHOME") "/.agents/skills"))
  (subpath (string-append (param "USERHOME") "/.claude/skills"))
  (subpath (string-append (param "USERHOME") "/.codex/skills")))`
	cmd.Args = append([]string{"/usr/bin/sandbox-exec", "-D", "PROJECT=" + s.project.Root,
		"-D", "SPACE=" + s.project.Space, "-D", "USERHOME=" + home, "-p", profile}, cmd.Args...)
	cmd.Path = cmd.Args[0]
	return nil
}

// Only fixed, actionable messages can cross into the conversation, never
// the matching diagnostic (which may include prompt or account details).
type chatHint string

const codexModelHint chatHint = "Codex reported an unavailable or unsupported model. Clear the model override and Profiles → Codex → Default model to use the CLI default, then retry."

func (h chatHint) Error() string { return string(h) }

func cursorFailure(stderr []byte) chatHint {
	text := strings.ToLower(string(stderr))
	switch {
	case strings.Contains(text, "authentication required"), strings.Contains(text, "not logged in"), strings.Contains(text, "unauthenticated"):
		return "Cursor CLI couldn’t use your sign-in. Run ~/.local/bin/cursor-agent login in Terminal, then retry."
	case strings.Contains(text, "workspace context exclusion is not allowed"):
		return "Cursor doesn’t allow workspace exclusion for this account or model. Reopen the latest GhostPlex build and retry."
	case strings.Contains(text, "sandbox-exec:"):
		return "GhostPlex couldn’t start Cursor in the macOS sandbox. Choose another CLI."
	case strings.Contains(text, "unknown option"), strings.Contains(text, "unrecognized option"):
		return "Cursor CLI doesn’t support a required chat option. Update Cursor CLI, then retry."
	case strings.Contains(text, "invalid model"), strings.Contains(text, "unknown model"), strings.Contains(text, "model not found"):
		return "Cursor CLI rejected the model. Clear the model field or choose an ID from cursor-agent models."
	case strings.Contains(text, "[invalid_argument]"):
		return "Cursor rejected a request setting. Check the selected model or try another CLI."
	case strings.Contains(text, "[resource_exhausted]"), strings.Contains(text, "rate limit"):
		return "Cursor reported a usage or rate limit. Check your plan or try again later."
	case strings.Contains(text, "[unavailable]"), strings.Contains(text, "enotfound"), strings.Contains(text, "econnreset"):
		return "Cursor’s service couldn’t be reached. Check your connection and try again."
	default:
		return ""
	}
}

// Never log prompts, raw stdout, stderr, or client diagnostics (which can
// contain private data). Bound the capture even for a broken CLI.
type capture struct {
	buf       bytes.Buffer
	truncated bool
	limit     int
}

func (b *capture) Write(p []byte) (int, error) {
	// Drain excess diagnostics without breaking an otherwise valid reply.
	limit := b.limit
	if limit == 0 {
		limit = 128 << 10
	}
	n := min(len(p), limit-b.buf.Len())
	b.truncated = b.truncated || n < len(p)
	b.buf.Write(p[:n])
	return len(p), nil
}

func (a adapter) run(ctx context.Context, path, dir, prompt string) (answer string, failure error) {
	cmd := exec.CommandContext(ctx, path, a.args...)
	var output, diagnostic capture
	stage := "prepare private workspace"
	if a.debug != nil {
		start := time.Now()
		defer func() {
			if failure != nil || ctx.Err() != nil || strings.TrimSpace(answer) == "" {
				a.debug.record(ctx, start, stage, cmd, &diagnostic)
			}
		}()
	}
	cmd.Dir = dir
	if dir == "" {
		temp, err := os.MkdirTemp("", "ghostplex-run-*")
		if err != nil {
			return "", errors.New("Cannot create a private working directory.")
		}
		defer os.RemoveAll(temp)
		cmd.Dir = temp
		if a.prepareTemp != nil {
			if err := a.prepareTemp(cmd); err != nil {
				if hint, ok := err.(chatHint); ok {
					return "", hint
				}
				return "", errors.New("Cannot prepare a private CLI profile.")
			}
		}
	} else if a.prepareTemp != nil {
		return "", errors.New("This CLI requires a private working directory.")
	}
	if a.search != nil {
		stage = "check live search support"
		if err := a.search.prepare(ctx, path, cmd.Dir); err != nil {
			return "", err
		}
		output.limit = 4 << 20 // Bound JSONL overhead separately from the final answer.
	}
	cmd.WaitDelay = 2 * time.Second
	cancelGroup(cmd)
	cmd.Stdin, cmd.Stdout = strings.NewReader(prompt), &output
	if a.search != nil {
		a.search.stream.output = &output
		cmd.Stdout = a.search
	}
	if a.failureHint != nil || a.debug != nil {
		cmd.Stderr = &diagnostic
	}
	stage = "start CLI"
	if err := cmd.Run(); err != nil {
		if a.search != nil {
			_, _ = a.search.decode(output.buf.Bytes())
		}
		if cmd.ProcessState != nil {
			stage = "run CLI"
		}
		if a.failureHint != nil {
			if hint := a.failureHint(diagnostic.buf.Bytes()); hint != "" {
				return "", hint
			}
		}
		return "", errors.New("CLI failed. Check its version and sign-in in Terminal. No draft saved.")
	}
	if output.truncated {
		stage = "reply exceeded 128 KiB"
		if a.search != nil {
			stage = "event stream exceeded 4 MiB"
			_, _ = a.search.decode(output.buf.Bytes())
		}
		return "", invalidReply
	}
	if !utf8.Valid(output.buf.Bytes()) {
		stage = "invalid UTF-8 reply"
		return "", invalidReply
	}
	stage = "decode CLI result"
	answer, failure = a.unwrap(output.buf.Bytes())
	if failure == nil {
		stage = "empty reply"
	}
	return answer, failure
}
