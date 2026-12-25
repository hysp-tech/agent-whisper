package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// One worker owns this record. Never store event bodies, search queries,
// intermediate commentary, reasoning, or provider diagnostics in history.
type webSearch struct {
	activity   string
	configured bool
	report     func(string)
	stream     webStream
}

// Probe only on Send, in the worker's empty directory, without prompt input.
// A recognized switch is not proof that the account or model can search.
func (w *webSearch) prepare(ctx context.Context, path, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "exec", "--ignore-user-config", "--web-search", "live", "--json", "--help")
	var help capture
	cmd.Dir, cmd.Stdout, cmd.WaitDelay = dir, &help, time.Second
	cancelGroup(cmd)
	if cmd.Run() != nil || !bytes.Contains(help.buf.Bytes(), []byte("--web-search")) || !bytes.Contains(help.buf.Bytes(), []byte("--json")) {
		w.activity = "unavailable"
		w.emit("unavailable")
		return chatHint("Couldn’t confirm live search support. Update Codex CLI or choose Chat in Tools. Your message wasn’t sent.")
	}
	w.configured = true
	w.emit("ready")
	return nil
}

// The stdout writer owns the stream until cmd.Run returns. Only complete
// JSONL lines produce events. Never interpret Markdown or a partial line.
type webStream struct {
	output                                         *capture
	offset, count                                  int
	answer                                         string
	done, failed, started, completed, searchFailed bool
}

func (w *webSearch) emit(kind string) {
	if w.report != nil {
		w.report(kind)
	}
}

func (w *webSearch) Write(p []byte) (int, error) {
	s := &w.stream
	previous := s.output.buf.Len()
	n, err := s.output.Write(p)
	data := s.output.buf.Bytes()
	for i, b := range data[previous:] {
		if b == '\n' {
			end := previous + i + 1
			w.line(data[s.offset:end])
			s.offset = end
		}
	}
	return n, err
}

func (w *webSearch) line(line []byte) {
	s := &w.stream
	if s.failed || len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var event struct {
		Type string
		Item struct{ Type, Text, Phase, Status string }
	}
	if json.Unmarshal(line, &event) != nil || event.Type == "" {
		s.failed = true
		return
	}
	switch event.Type {
	case "turn.failed":
		s.failed = true
	case "turn.completed":
		s.done = true
	case "item.started", "item.updated", "item.completed", "item.failed":
		switch event.Item.Type {
		case "web_search":
			kind := "search-started"
			if event.Type == "item.failed" || event.Item.Status == "failed" || event.Item.Status == "error" {
				s.searchFailed = true
				kind = "search-failed"
			} else if event.Type == "item.completed" && (event.Item.Status == "" || event.Item.Status == "completed" || event.Item.Status == "success") {
				s.completed = true
				kind = "search-completed"
			} else if s.started && event.Type != "item.started" {
				return
			}
			s.started = true
			// Bound database writes even from a noisy or malformed client.
			s.count++
			if s.count <= 24 {
				w.emit(kind)
			} else if s.count == 25 {
				w.emit("more")
			}
		case "agent_message":
			if event.Type == "item.completed" && (event.Item.Phase == "" || event.Item.Phase == "final_answer") {
				s.answer = event.Item.Text
			}
		}
	}
}

func (w *webSearch) decode(data []byte) (string, error) {
	s := &w.stream
	for line := range bytes.Lines(data[s.offset:]) {
		w.line(line)
	}
	defer func() { w.stream = webStream{} }()
	switch {
	case s.completed && s.searchFailed:
		w.activity = "mixed"
	case s.searchFailed:
		w.activity = "failed"
	case s.completed:
		w.activity = "completed"
	case s.started:
		w.activity = "attempted"
	default:
		w.activity = "unreported"
		w.emit("unreported")
	}
	if !s.done || s.failed || s.answer == "" || len(s.answer) > 128<<10 {
		return "", invalidReply
	}
	return s.answer, nil
}
