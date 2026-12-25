package desktop

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The native menu owns this setting. Each enabled interval gets a fresh buffer:
// a late worker from a previous interval can't repopulate the current reports.
func (s *session) setChatDebug(enabled bool) {
	if !enabled {
		s.debug = nil
	} else if s.debug == nil {
		s.debug = &chatReports{}
	}
}

const maxChatReports = 20

type chatReport struct {
	thread string
	id     int64
	text   string
}

type chatReports struct {
	mu      sync.Mutex
	reports []chatReport
}

func (d *chatReports) add(r chatReport) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.reports) == maxChatReports {
		d.reports = d.reports[1:]
	}
	d.reports = append(d.reports, r)
}

// Snapshots carry only availability, never the report itself. nil means off.
func (d *chatReports) turns(thread string) []int64 {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := []int64{}
	for _, r := range d.reports {
		if r.thread == thread {
			ids = append(ids, r.id)
		}
	}
	return ids
}

func (d *chatReports) read(thread string, id int64) (string, error) {
	if d != nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, r := range d.reports {
			if r.thread == thread && r.id == id {
				return r.text, nil
			}
		}
	}
	return "", errors.New("No report for this attempt. Enable GhostPlex → Debug Failed Chats before sending again.")
}

type chatTrace struct {
	store           *chatReports
	thread, harness string
	id              int64
	profile         harnessProfile
	search          *webSearch
	tools           toolPolicy
}

// Never interpolate a CLI line, exception message, argv, path, or environment.
// Diagnostics can echo the whole request, even in the middle of an error line.
var httpStatus = regexp.MustCompile(`(?i)\b(?:http(?:/[0-9.]+)?|status(?: code)?)[ :=]+([45][0-9]{2})\b`)

func modelUnavailable(text string) bool {
	for _, pattern := range []string{"model_not_found", "unknown model", "model not found", "invalid model", "unsupported model", "model is not supported", "model does not exist", "model is not available", "does not support this model"} {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}

func failureSignals(stderr []byte) string {
	text := strings.ToLower(string(stderr))
	var signals []string
	if m := httpStatus.FindStringSubmatch(text); m != nil {
		signals = append(signals, "HTTP "+m[1])
	}
	if modelUnavailable(text) {
		signals = append(signals, "model unavailable or unsupported")
	}
	for _, group := range [][]string{
		{"sign-in or authorization", "unauthorized", "unauthenticated", "authentication required", "not logged in", "invalid_api_key", "token expired", "forbidden"},
		{"usage limit", "rate limit", "rate_limit", "resource_exhausted", "insufficient_quota"},
		{"unsupported CLI option", "unknown option", "unrecognized option", "unexpected argument", "unknown argument", "unknown flag"},
		{"unsupported request setting", "invalid_argument", "unsupported_parameter", "unsupported_value", "unsupported value", "invalid_request_error"},
		{"context limit", "context_length_exceeded", "context window", "prompt is too long"},
		{"connection failure", "econnreset", "econnrefused", "enotfound", "connection refused", "stream disconnected", "error sending request", "timed out", "failed to connect"},
		{"local permission failure", "permission denied", "sandbox-exec:"},
	} {
		for _, pattern := range group[1:] {
			if strings.Contains(text, pattern) {
				signals = append(signals, group[0])
				break
			}
		}
	}
	if len(signals) == 0 {
		return "no recognized CLI diagnostic"
	}
	return strings.Join(signals, "; ")
}

func (t *chatTrace) record(ctx context.Context, start time.Time, stage string, cmd *exec.Cmd, stderr *capture) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		stage = "reply timeout"
	}
	exit := "not started"
	if cmd.ProcessState != nil {
		exit = fmt.Sprint(cmd.ProcessState.ExitCode())
		if exit == "-1" {
			exit = "terminated by signal"
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Private chat · %s/%s · %s\n", runtime.GOOS, runtime.GOARCH, start.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "Harness: %s\nModel: %s\nEffort: %s · Detail: %s\n", t.harness, defaultOption(t.profile.Model), defaultOption(t.profile.Effort), defaultOption(t.profile.Verbosity))
	if t.harness == "codex" {
		b.WriteString("Mode: --ignore-user-config\n")
	}
	mode := t.tools.Mode
	if mode == "" {
		mode = "chat"
	}
	configured, activity := "none", "off"
	if t.search != nil {
		activity = t.search.activity
		if t.search.configured {
			configured = "live web only"
		}
	}
	fmt.Fprintf(&b, "Tools: %s · requested web: %t · configured: %s · search events: %s\n", mode, t.tools.Web, configured, activity)
	if t.tools.MCP != "" {
		b.WriteString("MCP: reviewed requests via GhostPlex only (not a CLI permission)\n")
	}
	if t.tools.Python {
		b.WriteString("Python: manual local runs only (not a CLI permission)\n")
	}
	fmt.Fprintf(&b, "Elapsed: %s · Timeout: %s\nStage: %s\nExit code: %s\n", time.Since(start).Round(time.Millisecond), t.profile.duration(), stage, exit)
	fmt.Fprintf(&b, "Signals: %s\n", failureSignals(stderr.buf.Bytes()))
	if stderr.truncated {
		b.WriteString("Diagnostic input truncated\n")
	}
	b.WriteString("\nGhostPlex stack (most recent first)\n")
	var pcs [8]uintptr
	n := runtime.Callers(3, pcs[:]) // Skip Callers, record and the deferred capture wrapper.
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if _, name, ok := strings.Cut(frame.Function, "/internal/desktop."); ok {
			fmt.Fprintf(&b, "  %s  %s:%d\n", name, filepath.Base(frame.File), frame.Line)
		}
		if !more {
			break
		}
	}
	t.store.add(chatReport{t.thread, t.id, b.String()})
}

func defaultOption(value string) string {
	if value == "" {
		return "CLI default"
	}
	return value
}
