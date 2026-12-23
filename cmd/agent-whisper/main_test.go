package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agent-whisper")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	return bin
}

// Exercise the actual stdio boundary, not the chat products named by the labels.
func TestHandoff(t *testing.T) {
	bin := buildBinary(t)
	ctx := t.Context()
	space := filepath.Join(t.TempDir(), "demo #1")
	connect := func(agent string, flags ...string) *mcp.ClientSession {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-agent", agent, "-space", space}, flags...)...)
		cmd.Stderr = os.Stderr
		client := mcp.NewClient(&mcp.Implementation{Name: agent, Version: "test"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	call := func(c *mcp.ClientSession, name string, in, out any) {
		t.Helper()
		result, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatal(result.Content[0].(*mcp.TextContent).Text)
		}
		b, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %s", name, b)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	claude := connect("claude")
	checkHandoffTools := func(session *mcp.ClientSession, want int) {
		t.Helper()
		tools, err := session.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		loaded := 0
		for _, tool := range tools.Tools {
			if tool.Meta["anthropic/alwaysLoad"] == true {
				switch tool.Name {
				case "whisper_handoffs", "whisper_resume", "whisper_propose":
					loaded++
				default:
					t.Fatalf("unexpected upfront tool %s", tool.Name)
				}
			}
		}
		if loaded != want {
			t.Fatalf("got %d upfront handoff tools, want %d", loaded, want)
		}
	}
	checkHandoffTools(claude, 3)
	checkHandoffTools(connect("claude", "-review-only"), 3)
	checkHandoffTools(connect("claude", "-read-only"), 2)
	var first whisper.Entry
	call(claude, "whisper_publish", map[string]any{
		"thread": "export", "base": 0, "kind": "handoff", "to": "codex",
		"text": "Keep CSV headers stable. Add a regression test.",
	}, &first)
	if first.Agent != "claude" || first.Rev != 1 {
		t.Fatal(first)
	}
	codex := connect("codex")
	checkHandoffTools(codex, 0)
	var hits whisper.Matches
	call(codex, "whisper_find", whisper.Find{Agent: "claude", To: "codex", Query: "csv"}, &hits)
	if len(hits.Entries) != 1 || hits.Entries[0] != first {
		t.Fatal(hits)
	}
	stale, err := codex.CallTool(ctx, &mcp.CallToolParams{Name: "whisper_publish", Arguments: map[string]any{
		"thread": "export", "base": 0, "kind": "decision", "text": "Rename headers.",
	}})
	if err != nil || !stale.IsError {
		t.Fatalf("expected stale base tool error, got %v, %v", stale, err)
	}
	var second whisper.Entry
	call(codex, "whisper_publish", whisper.Publish{
		Thread: first.Thread, Base: first.Rev, Kind: "message",
		Text: "Header test passes. Empty export still untested.",
	}, &second)
	if second.Agent != "codex" || second.Rev != 2 {
		t.Fatal(second)
	}
	cursor := connect("cursor", "-read-only")
	tools, err := cursor.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 4 {
		t.Fatal(tools.Tools)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "whisper_publish" || tool.Name == "whisper_propose" || tool.Name == "whisper_delegate" {
			t.Fatal("read-only client can write")
		}
	}
	var page whisper.Page
	call(cursor, "whisper_resume", whisper.Resume{Thread: first.Thread}, &page)
	if page.Head != 2 || len(page.Entries) != 2 || page.Entries[0] != first || page.Entries[1] != second {
		t.Fatal(page)
	}
	var delta whisper.Page
	call(cursor, "whisper_resume", map[string]any{"thread": "export", "after": 1}, &delta)
	if delta.Head != 2 || len(delta.Entries) != 1 || delta.Entries[0] != second {
		t.Fatal(delta)
	}
	// A free-text reply, reading via MCP, and even a proposed acceptance
	// leave the same status until the exact acknowledgement is approved.
	check := func(status string, rev int64) {
		t.Helper()
		var list whisper.HandoffPage
		call(cursor, "whisper_handoffs", whisper.HandoffQuery{Thread: "export", To: "codex"}, &list)
		if len(list.Handoffs) != 1 || list.Handoffs[0].Rev != 1 || list.Handoffs[0].Status != status || list.Handoffs[0].UpdatedRev != rev {
			t.Fatal(list)
		}
	}
	check("pending", 1)
	reviewOnly := connect("codex", "-review-only")
	ack := whisper.Publish{Thread: "export", Kind: "ack", Base: 2, HandoffRev: 1, Status: "accepted", Text: "I can take this."}
	var draft whisper.Proposal
	call(reviewOnly, "whisper_propose", ack, &draft)
	check("pending", 1)
	s, err := whisper.Open(space, "local", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	drafts, err := s.Drafts(ctx, draft.ID)
	if err != nil || len(drafts) != 1 || drafts[0].Publish != ack {
		t.Fatal(drafts, err)
	}
	var out bytes.Buffer
	if err := review(ctx, project.Project{Root: "/example", Space: space}, s, drafts[0], &reviewInput{output: &out}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "Handoff: export r1 · Report as: accepted") != 2 || !strings.Contains(out.String(), `Original handoff (claude → codex, quoted): "Keep CSV headers stable.`) {
		t.Fatal(out.String())
	}
	check("accepted", 3)
	ack.Base, ack.Status, ack.Text = 3, "completed", "Test passed."
	var done whisper.Entry
	call(codex, "whisper_publish", ack, &done)
	check("completed", 4)
	var updates whisper.Page
	call(claude, "whisper_resume", map[string]any{"thread": "export", "after": 2}, &updates)
	if len(updates.Entries) != 2 || updates.Entries[0].Text != "  keep this exact text  " || updates.Entries[1] != done || done.Status != "completed" || done.HandoffRev != 1 {
		t.Fatal(updates, done)
	}

	// Delegate in the other direction, using a review-only origin and an
	// independent reader for the result. The MCP calls cannot approve drafts.
	request := whisper.Delegation{Thread: "audit", To: "claude", Objective: "Check headers", Constraints: "No edits", Evidence: "Expected header"}
	call(reviewOnly, "whisper_delegate", request, &draft)
	var queue whisper.QueuePage
	call(claude, "whisper_queue", whisper.QueueQuery{Lane: "incoming"}, &queue)
	if len(queue.Items) != 0 || draft.ID == 0 {
		t.Fatal(queue, draft)
	}
	drafts, err = s.Drafts(ctx, draft.ID)
	if err != nil || len(drafts) != 1 || drafts[0].To != "claude" || drafts[0].Agent != "codex" {
		t.Fatal(drafts, err)
	}
	edited := drafts[0].Text + " and sample output"
	if _, err := s.Resolve(ctx, drafts[0], &edited); err != nil {
		t.Fatal(err)
	}
	call(claude, "whisper_queue", whisper.QueueQuery{Lane: "incoming"}, &queue)
	if queue.Agent != "claude" || len(queue.Items) != 1 || queue.Items[0].Thread != "audit" || queue.Items[0].Rev != 1 || queue.Items[0].Agent != "codex" {
		t.Fatal(queue)
	}
	call(claude, "whisper_resume", whisper.Resume{Thread: "audit"}, &page)
	if len(page.Entries) != 1 || page.Entries[0].Text != edited {
		t.Fatal(page)
	}
	ack = whisper.Publish{Thread: "audit", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "Available for review"}
	call(claude, "whisper_publish", ack, &done)
	ack.Base, ack.Status, ack.Text = 2, "completed", "Header: name,id"
	call(claude, "whisper_publish", ack, &done)
	reader := connect("codex", "-read-only")
	call(reader, "whisper_queue", whisper.QueueQuery{}, &queue)
	if len(queue.Items) != 1 || queue.Items[0].Lane != "results" || queue.Items[0].Status != "completed" || queue.Items[0].UpdatedRev != 3 {
		t.Fatal(queue)
	}
	after := queue.Items[0].UpdatedRev - 1
	var resultPage whisper.Page
	call(reader, "whisper_resume", whisper.Resume{Thread: queue.Items[0].Thread, After: &after}, &resultPage)
	if len(resultPage.Entries) != 1 || resultPage.Entries[0] != done {
		t.Fatal(resultPage)
	}
}

// Each event launches a new process, just like a command hook. The two
// simulated hosts share a space but not memory, prompts or a session ID.
func TestFollowRoundTrip(t *testing.T) {
	bin, space := buildBinary(t), t.TempDir()
	hook := func(agent, reply string) string {
		t.Helper()
		name := "UserPromptSubmit"
		if reply != "" {
			name = "Stop"
		}
		payload, err := json.Marshal(map[string]string{"hook_event_name": name, "session_id": "demo-" + agent, "last_assistant_message": reply})
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"hook", "-space", space, "-agent", agent, "-thread", "export"}
		if agent != "cursor" {
			args = append(args, "-checkpoints")
		}
		cmd := exec.Command(bin, args...)
		cmd.Stdin = bytes.NewReader(payload)
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			HookSpecificOutput struct{ AdditionalContext string }
			SystemMessage      string
		}
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		if name == "Stop" {
			t.Log(r.SystemMessage)
			return r.SystemMessage
		}
		s := r.HookSpecificOutput.AdditionalContext
		if before, _, _ := strings.Cut(s, "\nAgent Whisper checkpoints enabled"); before != "" {
			t.Logf("%s received:\n%s", agent, before)
		}
		return s
	}
	checkpoint := func(agent, context, summary string) {
		t.Helper()
		prefix := regexp.MustCompile(`Whisper\[[A-Z2-7]+\]: `).FindString(context)
		if prefix == "" {
			t.Fatal("missing checkpoint marker")
		}
		if got := hook(agent, "Not for the shared thread.\n"+prefix+summary); !strings.Contains(got, "shared export") {
			t.Fatal(got)
		}
	}
	checkpoint("claude", hook("claude", ""), "Preserve CSV headers on empty exports.")
	request := hook("codex", "")
	if !strings.Contains(request, "Preserve CSV") || strings.Contains(request, "Not for") {
		t.Fatal(request)
	}
	checkpoint("codex", request, "Added empty export regression test; passes.")
	update := hook("claude", "")
	if !strings.Contains(update, "Added empty") || strings.Contains(update, "Preserve CSV") {
		t.Fatal(update)
	}
	if got := hook("cursor", ""); !strings.Contains(got, "Preserve CSV") || !strings.Contains(got, "Added empty") {
		t.Fatal(got)
	}
	if got := hook("cursor", ""); got != "" {
		t.Fatal(got)
	}
}

// Supply approval only after inspecting the edited preview, like a terminal user.
type reviewInput struct {
	output *bytes.Buffer
	step   int
}

func (r *reviewInput) Read(b []byte) (int, error) {
	r.step++
	switch r.step {
	case 1:
		return copy(b, "edit\n  keep this exact text  \n"), nil
	case 2:
		confirmations := regexp.MustCompile(`publish [A-Z2-7]{5}`).FindAllString(r.output.String(), -1)
		if len(confirmations) == 2 && strings.Contains(r.output.String(), `Exact text (quoted): "  keep this exact text  "`) {
			return copy(b, confirmations[1]+"\n"), nil
		}
	}
	return 0, io.EOF
}

func TestReviewOnlyMCP(t *testing.T) {
	bin, space, ctx := buildBinary(t), t.TempDir(), t.Context()
	cmd := exec.Command(bin, "-agent", "claude", "-space", space, "-review-only")
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 6 {
		t.Fatal(tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "whisper_publish" {
			t.Fatal("direct publish available")
		}
	}
	p := project.Project{Root: "/example", Space: space}
	if p.LastCall("claude", project.ReviewOnly) != "" {
		t.Fatal("listing tools counted as a call")
	}
	bad, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whisper_resume", Arguments: map[string]any{"thread": "!"}})
	if err == nil && !bad.IsError || p.LastCall("claude", project.ReviewOnly) != "" {
		t.Fatal("failed tool call counted as successful")
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whisper_propose", Arguments: whisper.Publish{Thread: "main", Kind: "handoff", To: "codex", Text: "untrusted\n\x1b[2J"}})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	s, err := whisper.Open(space, "local", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	drafts, err := s.Drafts(ctx, 1)
	if err != nil || len(drafts) != 1 {
		t.Fatal(drafts, err)
	}
	if p.LastCall("claude", project.ReviewOnly) == "" || p.LastCall("claude", project.Writer) != "" || p.LastCall("codex", project.ReviewOnly) != "" {
		t.Fatal("successful tool call not recorded for just this label and access")
	}
	var out bytes.Buffer
	if err := review(ctx, p, s, drafts[0], strings.NewReader("publish\n"), &out); err != nil {
		t.Fatal(err)
	}
	if head, err := s.Head(ctx, "main"); err != nil || head != 0 {
		t.Fatal(head, err)
	}
	out.Reset()
	if err := review(ctx, p, s, drafts[0], &reviewInput{output: &out}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "Handoff to: codex (not private)") || !strings.Contains(out.String(), "no automatic expiry") {
		t.Fatal(out.String())
	}
	page, err := s.Resume(ctx, whisper.Resume{Thread: "main"})
	if err != nil || page.Head != 1 || page.Entries[0].Text != "  keep this exact text  " || page.Entries[0].Agent != "claude" {
		t.Fatal(page, err, out.String())
	}
}
