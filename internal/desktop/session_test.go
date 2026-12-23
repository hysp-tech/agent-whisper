package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func fixture(t *testing.T) (*session, *whisper.Store) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENT_WHISPER_HOME", filepath.Join(t.TempDir(), "store"))
	t.Chdir(t.TempDir())
	p, err := project.Locate(true)
	if err != nil {
		t.Fatal(err)
	}
	return &session{project: p}, writer(t, p.Space, "claude")
}

func writer(t *testing.T, space, label string) *whisper.Store {
	t.Helper()
	store, err := whisper.Open(space, label, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestDesktopSnapshot(t *testing.T) {
	s, agent := fixture(t)
	ctx := t.Context()
	v, err := s.snapshot(ctx, request{})
	if err != nil || v.Thread != "main" || len(v.Threads) != 1 || v.Pending != 0 || len(v.Agents) != 0 {
		t.Fatal(v, err)
	}
	if _, err := s.project.Connect("claude", project.Writer, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.project.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	for i := range 22 {
		if _, err := agent.Publish(ctx, whisper.Publish{Thread: "work", Base: int64(i), Kind: "handoff", To: "codex", Text: "public <b>"}); err != nil {
			t.Fatal(err)
		}
	}
	for range 6 {
		if _, err := agent.Propose(ctx, whisper.Publish{Thread: "other", Kind: "message", Text: "private body"}); err != nil {
			t.Fatal(err)
		}
	}
	raw := s.respond(`{"Action":"snapshot"}`)
	var wire struct {
		Data  view
		Error string
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil || wire.Error != "" || strings.Contains(raw, "private body") || strings.Contains(raw, "<b>") {
		t.Fatal(err, wire.Error, "unsafe snapshot")
	}
	v = wire.Data
	if v.Thread != "work" || len(v.Threads) != 3 || v.Threads[1].Name != "other" || v.Threads[1].Head != 0 || v.Pending != 6 || len(v.Drafts) != 6 {
		t.Fatal(v)
	}
	if len(v.Agents) != 1 || v.Agents[0].Thread != "work" || v.LastPublished["claude"].Rev != 22 || len(v.Entries) != 20 || v.Entries[0].Rev != 3 || v.Tracking.NextBefore != 15 {
		t.Fatal(v)
	}
	older, err := s.snapshot(ctx, request{Thread: "work", DesktopPage: whisper.DesktopPage{Before: 3, HandoffsBefore: 15}})
	if err != nil || older.Head != 22 || len(older.Entries) != 2 || older.Entries[1].Rev != 2 || older.Tracking.Handoffs[0].Rev != 14 {
		t.Fatal(older, err)
	}
	s.initial = "."
	if v, err := s.snapshot(ctx, request{}); err != nil || v.Thread != "main" || v.Agents[0].Thread != "work" {
		t.Fatal(v, err)
	}
	if _, err := os.Stat(filepath.Join(s.project.Space, "follow.sqlite")); !os.IsNotExist(err) {
		t.Fatal("opened a cursor", err)
	}
	if _, err := s.snapshot(ctx, request{Thread: "../invalid"}); err == nil {
		t.Fatal("invalid thread")
	}
}

func TestReviewBoundToPreview(t *testing.T) {
	s, agent := fixture(t)
	ctx := t.Context()
	if _, err := agent.Publish(ctx, whisper.Publish{Thread: "main", Kind: "handoff", To: "codex", Text: "review\n\u202e"}); err != nil {
		t.Fatal(err)
	}
	codex := writer(t, s.project.Space, "codex")
	p, err := codex.Propose(ctx, whisper.Publish{Thread: "main", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "draft\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.inspect(ctx, 0); err == nil {
		t.Fatal("loaded all drafts")
	}
	d, err := s.inspect(ctx, p.ID)
	if err != nil || !strings.Contains(d.Original, `claude → codex: "review\n\u202e"`) {
		t.Fatal(d, err)
	}
	deny := func(r request) {
		t.Helper()
		if _, err := s.handle(ctx, r); err == nil {
			t.Fatal("unexpected success", r.Action)
		}
	}
	deny(request{Action: "publish", Token: d.Token})
	empty := " "
	deny(request{Action: "preview", Token: d.Token, Text: &empty})
	first, err := s.handle(ctx, request{Action: "preview", Token: d.Token})
	if err != nil {
		t.Fatal(err)
	}
	original := first.(review)
	if original.Quoted != `"draft\r\n"` || original.Code == "" {
		t.Fatal(original)
	}
	text := " Checked\n\u202e ✓ "
	second, err := s.handle(ctx, request{Action: "preview", Token: original.Token, Text: &text})
	if err != nil {
		t.Fatal(err)
	}
	edited := second.(review)
	if edited.Quoted != strconv.Quote(text) || edited.Token == original.Token {
		t.Fatal(edited)
	}
	deny(request{Action: "publish", Token: original.Token, Code: original.Code})
	deny(request{Action: "publish", Token: edited.Token, Code: "wrong"})
	deny(request{Action: "publish", Token: edited.Token, Code: edited.Code, Text: &empty})
	approval := request{Action: "publish", Token: edited.Token, Code: edited.Code}
	if _, err := s.handle(ctx, approval); err != nil {
		t.Fatal(err)
	}
	deny(approval)
	v, err := s.snapshot(ctx, request{})
	if err != nil || v.Pending != 0 || v.Head != 2 || v.Entries[1].Text != text || v.Entries[1].Agent != "codex" || v.Tracking.Handoffs[0].Status != "accepted" {
		t.Fatal(v, err)
	}
}

func TestReviewRacesAndCancel(t *testing.T) {
	s, agent := fixture(t)
	ctx := t.Context()
	p := whisper.Publish{Thread: "main", Kind: "decision", Text: "original"}
	proposal, err := agent.Propose(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.inspect(ctx, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "cancel", Token: d.Token}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "discard", Token: d.Token}); err == nil {
		t.Fatal("discarded after cancel")
	}
	d, err = s.inspect(ctx, proposal.ID)
	if err != nil || d.Draft.Text != "original" {
		t.Fatal(d, err)
	}
	preview, err := s.handle(ctx, request{Action: "preview", Token: d.Token})
	if err != nil {
		t.Fatal(err)
	}
	v := preview.(review)
	if _, err := agent.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "publish", Token: v.Token, Code: v.Code}); !errors.Is(err, whisper.ErrConflict) {
		t.Fatal(err)
	}
	d, err = s.inspect(ctx, proposal.ID)
	if err != nil || d.Head == d.Draft.Base {
		t.Fatal(d, err)
	}
	if _, err := s.handle(ctx, request{Action: "preview", Token: d.Token}); !errors.Is(err, whisper.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "discard", Token: d.Token}); err != nil {
		t.Fatal(err)
	}
	if v, err := s.snapshot(ctx, request{}); err != nil || v.Pending != 0 || v.Head != 1 {
		t.Fatal(v, err)
	}
	p.Base = 1
	other, err := agent.Propose(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	d, err = s.inspect(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Resolve(ctx, d.Draft, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "discard", Token: d.Token}); err == nil {
		t.Fatal("resolved twice")
	}
}

func TestAssignmentThroughResult(t *testing.T) {
	s, claude := fixture(t)
	ctx := t.Context()
	if _, err := s.project.Connect("claude", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.project.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	brief := "Check the CSV export."
	result, err := s.handle(ctx, request{Action: "assign", Thread: "export", To: "claude", Text: &brief})
	if err != nil {
		t.Fatal(err)
	}
	id := result.(whisper.Proposal).ID
	if v, err := s.snapshot(ctx, request{Thread: "export"}); err != nil || v.Head != 0 || v.Pending != 1 || len(v.Tracking.Handoffs) != 0 || !v.Agents[0].CanAssign {
		t.Fatal(v, err)
	}
	if matches, err := claude.Find(ctx, whisper.Find{}); err != nil || len(matches.Entries) != 0 {
		t.Fatal(matches, err)
	}
	approve := func(id int64, edit *string) {
		t.Helper()
		d, err := s.inspect(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.handle(ctx, request{Action: "preview", Token: d.Token, Text: edit})
		if err != nil {
			t.Fatal(err)
		}
		v := result.(review)
		if _, err := s.handle(ctx, request{Action: "publish", Token: v.Token, Code: v.Code}); err != nil {
			t.Fatal(err)
		}
	}
	edited := "Suggest an empty CSV export test. No file changes."
	approve(id, &edited)
	focus := request{Thread: "export", DesktopPage: whisper.DesktopPage{HandoffRev: 1}}
	v, err := s.snapshot(ctx, focus)
	if err != nil || v.HandoffRev != 1 || len(v.Entries) != 1 || v.Pending != 0 || v.Tracking.Handoffs[0].Status != "pending" {
		t.Fatal(v, err)
	}
	if e := v.Entries[0]; e.Agent != "user" || e.Kind != "handoff" || e.To != "claude" || e.Text != edited || e.Thread != "export" {
		t.Fatal(e)
	}
	ack := whisper.Publish{Thread: "export", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "Can review"}
	for _, status := range []string{"accepted", "completed"} {
		if status == "completed" {
			ack.Base, ack.Status, ack.Text = 2, status, "Assert header only, in the original order."
		}
		p, err := claude.Propose(ctx, ack)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.snapshot(ctx, focus)
		if err != nil || len(v.Drafts) != 1 || v.Drafts[0].HandoffRev != 1 || v.Drafts[0].Status != status || v.Tracking.Handoffs[0].Status == status {
			t.Fatal(v, err)
		}
		if raw := s.respond(`{"Action":"snapshot","Thread":"export","HandoffRev":1}`); strings.Contains(raw, ack.Text) {
			t.Fatal("pending response text exposed")
		}
		approve(p.ID, nil)
	}
	v, err = s.snapshot(ctx, focus)
	if err != nil || v.Pending != 0 || v.Head != 3 || v.Tracking.Handoffs[0].Status != "completed" || len(v.Entries) != 3 || v.Entries[1].Status != "accepted" || v.Entries[2].Text != ack.Text {
		t.Fatal(v, err)
	}
}

func TestAssignmentChecksCurrentRecipientAndBase(t *testing.T) {
	s, agent := fixture(t)
	ctx := t.Context()
	for name, mode := range map[string]project.Access{"claude": project.Writer, "cursor": project.Reader, "codex": project.ReviewOnly} {
		if _, err := s.project.Connect(name, mode, false); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.snapshot(ctx, request{})
	if err != nil || len(v.Agents) != 3 || !v.Agents[0].CanAssign || !v.Agents[1].CanAssign || v.Agents[2].CanAssign {
		t.Fatal(v, err)
	}
	// The client was removed after the picker opened.
	if err := os.Remove(filepath.Join(s.project.Root, ".codex", "config.toml")); err != nil {
		t.Fatal(err)
	}
	brief, empty := "Read only", " "
	for _, r := range []request{
		{Thread: "main", To: "codex", Text: &brief},
		{Thread: "main", To: "cursor", Text: &brief},
		{Thread: "main", To: "unknown", Text: &brief},
		{Thread: "main", To: "claude"},
		{Thread: "main", To: "claude", Text: &empty},
		{To: "claude", Text: &brief},
	} {
		if _, err := s.assign(ctx, r); err == nil {
			t.Fatal("accepted invalid assignment", r)
		}
	}
	if _, err := agent.Publish(ctx, whisper.Publish{Thread: "main", Kind: "message", Text: "new context"}); err != nil {
		t.Fatal(err)
	}
	r := request{Thread: "main", To: "claude", Text: &brief}
	if _, err := s.assign(ctx, r); !errors.Is(err, whisper.ErrConflict) {
		t.Fatal(err)
	}
	if n, err := agent.DraftCount(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	r.Base = 1
	if _, err := s.assign(ctx, r); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopInboxActions(t *testing.T) {
	s, agent := fixture(t)
	ctx := t.Context()
	if _, err := s.project.Connect("claude", project.Writer, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.project.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	user := writer(t, s.project.Space, "user")
	if _, err := user.Publish(ctx, whisper.Publish{Thread: "export", Kind: "handoff", To: "claude", Text: "brief"}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Publish(ctx, whisper.Publish{Thread: "export", Base: 1, Kind: "ack", HandoffRev: 1, Status: "declined", Text: "no access"}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Propose(ctx, whisper.Publish{Thread: "drafts", Kind: "message", Text: "private draft"}); err != nil {
		t.Fatal(err)
	}
	call := func(raw string) view {
		t.Helper()
		result := s.respond(raw)
		var reply struct {
			Data  view
			Error string
		}
		if err := json.Unmarshal([]byte(result), &reply); err != nil || reply.Error != "" || strings.Contains(result, "private draft") {
			t.Fatal(result, err)
		}
		return reply.Data
	}
	const inbox = `{"Action":"snapshot","InboxFilter":"results"}`
	const board = `{"Action":"snapshot","Board":{"Thread":"export","To":"claude"}}`
	for range 2 {
		v := call(inbox)
		if v.Inbox.New != 2 || v.Inbox.Results != 1 || v.Inbox.Items[0].Report != "no access" || v.Pending != 1 || v.Thread != "main" {
			t.Fatal(v)
		}
		v = call(board)
		if v.Thread != "main" || v.Board == nil || v.Board.Results.Total != 1 || v.Board.Results.Cards[0].Thread != "export" ||
			v.Board.Results.Cards[0].Report != "no access" || v.Agents[0].Thread != "main" || v.Pending != 1 || v.Inbox.New != 2 {
			t.Fatal(v)
		}
	}
	call(`{"Action":"reviewResult","Thread":"export","HandoffRev":1,"ReplyRev":2}`)
	if v := call(board); v.Board.Results.Total != 0 || v.Inbox.New != 2 {
		t.Fatal(v)
	}
	if v := call(`{"Action":"snapshot","Board":{"IncludeReviewed":true}}`); v.Inbox.Results != 0 || !v.Board.Results.Cards[0].Reviewed {
		t.Fatal(v)
	}
	if v := call(inbox); v.Inbox.New != 2 || v.Inbox.Results != 0 || len(v.Inbox.Items) != 0 {
		t.Fatal(v)
	}
	call(`{"Action":"seen","Through":{"export":2}}`)
	v := call(`{"Action":"snapshot","Thread":"export","HandoffRev":1}`)
	if !v.Inbox.Reviewed || v.Inbox.New != 0 || v.Agents[0].Thread != "main" || v.Head != 2 || v.Pending != 1 {
		t.Fatal(v)
	}
	if _, err := os.Stat(filepath.Join(s.project.Space, "follow.sqlite")); !os.IsNotExist(err) {
		t.Fatal("opened a Follow cursor", err)
	}
}

func TestAssignmentOptionalSections(t *testing.T) {
	s, claude := fixture(t)
	ctx := t.Context()
	if _, err := s.project.Connect("claude", project.ReviewOnly, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ thread, constraints, evidence, want string }{
		{"objective-only", "", "", "Objective: Check export"},
		{"constraints-only", "Read only", "", "Objective: Check export\nConstraints: Read only"},
		{"evidence-only", " \t", "Cite lines", "Objective: Check export\nEvidence requested: Cite lines"},
		{"whitespace", "\n", "\u00a0", "Objective: Check export"},
	} {
		t.Run(tc.thread, func(t *testing.T) {
			p, err := s.assign(ctx, request{Thread: tc.thread, To: "claude", Objective: "Check export", Constraints: tc.constraints, Evidence: tc.evidence})
			if err != nil {
				t.Fatal(err)
			}
			d, err := s.inspect(ctx, p.ID)
			if err != nil || d.Draft.Text != tc.want || d.Head != 0 {
				t.Fatal(d, err)
			}
		})
	}
	if q, err := claude.Queue(ctx, whisper.QueueQuery{}); err != nil || len(q.Items) != 0 {
		t.Fatal(q, err)
	}
}

func TestStructuredAssignmentFromBoard(t *testing.T) {
	s, claude := fixture(t)
	ctx := t.Context()
	for name, access := range map[string]project.Access{"claude": project.ReviewOnly, "cursor": project.Reader} {
		if _, err := s.project.Connect(name, access, false); err != nil {
			t.Fatal(err)
		}
	}
	const raw = `{"Action":"assign","Thread":"new-task","Base":0,"To":"claude","Objective":"Check export","Constraints":"Read only","Evidence":"Cite lines"}`
	for _, bad := range []string{
		strings.Replace(raw, "claude", "cursor", 1), strings.Replace(raw, "new-task", "New task", 1),
		strings.Replace(raw, "Check export", " ", 1), strings.Replace(raw, "Cite lines", strings.Repeat("界", 1360), 1),
		strings.Replace(raw, `"Base":0`, `"Base":0,"Text":"other"`, 1),
	} {
		if reply := s.respond(bad); strings.Contains(reply, `"Error":""`) {
			t.Fatal(reply)
		}
	}
	if n, err := claude.DraftCount(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	var reply struct {
		Data  whisper.Proposal
		Error string
	}
	if err := json.Unmarshal([]byte(s.respond(raw)), &reply); err != nil || reply.Error != "" || reply.Data.ID == 0 {
		t.Fatal(reply, err)
	}
	if snapshot := s.respond(`{"Action":"snapshot","Board":{}}`); strings.Contains(snapshot, "Check export") || !strings.Contains(snapshot, `"Pending":1`) {
		t.Fatal(snapshot)
	}
	if q, err := claude.Queue(ctx, whisper.QueueQuery{}); err != nil || len(q.Items) != 0 {
		t.Fatal(q, err)
	}
	d, err := s.inspect(ctx, reply.Data.ID)
	if err != nil || d.Draft.Agent != "user" || d.Draft.To != "claude" || d.Draft.Text != "Objective: Check export\nConstraints: Read only\nEvidence requested: Cite lines" {
		t.Fatal(d, err)
	}
	edit := "Reviewed version"
	result, err := s.handle(ctx, request{Action: "preview", Token: d.Token, Text: &edit})
	if err != nil {
		t.Fatal(err)
	}
	preview := result.(review)
	if _, err := s.handle(ctx, request{Action: "publish", Token: preview.Token, Code: preview.Code}); err != nil {
		t.Fatal(err)
	}
	v, err := s.snapshot(ctx, request{Thread: "new-task", DesktopPage: whisper.DesktopPage{Board: &whisper.BoardQuery{}, HandoffRev: 1}})
	if err != nil || v.Pending != 0 || v.Board.Workloads["claude"].Pending != 1 || len(v.Entries) != 1 || v.Entries[0].Text != edit {
		t.Fatal(v, err)
	}
	if conflict := s.respond(raw); !strings.Contains(conflict, "revision_conflict:") {
		t.Fatal(conflict)
	}
}

func TestWorkflowBridge(t *testing.T) {
	s, store := fixture(t)
	ctx := t.Context()
	for _, name := range []string{"claude", "codex"} {
		if _, err := s.project.Connect(name, project.ReviewOnly, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.project.Connect("cursor", project.Reader, false); err != nil {
		t.Fatal(err)
	}
	r := request{Action: "createWorkflow", Plan: whisper.WorkflowPlan{Name: "export", Objective: "private workflow goal", Tasks: []whisper.WorkflowTask{{To: "claude", Focus: "tests"}, {To: "cursor", Focus: "design"}}}}
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("assigned read-only client")
	}
	r.Plan.Tasks[1].To = "codex"
	if _, err := s.handle(ctx, r); err != nil {
		t.Fatal(err)
	}
	if n, err := store.DraftCount(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	raw := s.respond(`{"Action":"snapshot","Workflow":""}`)
	if strings.Contains(raw, "private workflow goal") || !strings.Contains(raw, `"Name":"export"`) {
		t.Fatal(raw)
	}
	if s.preview != nil || len(s.jobs) != 0 {
		t.Fatal("started a run")
	}
}

func TestThreadPostWithoutAgentConnection(t *testing.T) {
	s, writer := fixture(t)
	ctx := t.Context()
	if _, err := s.handle(ctx, request{Action: "createThread", Thread: "notes", Settings: whisper.ThreadSettings{Pinned: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "editThread", Thread: "notes", Settings: whisper.ThreadSettings{Description: "local", Version: 1}}); err != nil {
		t.Fatal(err)
	}
	text := "Decision for everyone"
	r := request{Action: "post", Thread: "notes", Text: &text}
	proposal, err := s.handle(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.snapshot(ctx, request{Thread: "notes"})
	if err != nil || v.Head != 0 || v.Pending != 1 || len(v.Agents) != 0 || v.Threads[1].Description != "local" {
		t.Fatal(v, err)
	}
	d, err := s.inspect(ctx, proposal.(whisper.Proposal).ID)
	if err != nil || d.Draft.Agent != "user" || d.Draft.Kind != "message" || d.Draft.To != "" {
		t.Fatal(d, err)
	}
	if _, err := s.handle(ctx, request{Action: "publish", Token: d.Token}); err == nil {
		t.Fatal("published without preview")
	}
	preview, err := s.handle(ctx, request{Action: "preview", Token: d.Token})
	if err != nil {
		t.Fatal(err)
	}
	p := preview.(review)
	if _, err := writer.Publish(ctx, whisper.Publish{Thread: "notes", Kind: "message", Text: "advanced"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, request{Action: "publish", Token: p.Token, Code: p.Code}); !errors.Is(err, whisper.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := s.handle(ctx, r); !errors.Is(err, whisper.ErrConflict) {
		t.Fatal(err)
	}
	if count, err := writer.DraftCount(ctx); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
