package whisper

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestBoardAcrossThreads(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	user, agent := openTest(t, dir, "user"), openTest(t, dir, "claude")
	reader, err := Open(dir, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	page := DesktopPage{Board: &BoardQuery{}}
	if v := desktopView(t, reader, page); v.Board == nil || len(v.Board.Recipients) != 0 {
		t.Fatal(v)
	}
	for _, thread := range []string{"main", "export", "docs"} {
		publish(t, user, Publish{Thread: thread, Kind: "handoff", To: "claude", Text: thread + " brief"})
	}
	publish(t, user, Publish{Thread: "main", Base: 1, Kind: "handoff", To: "external", Text: strings.Repeat("好", 200)})
	publish(t, user, Publish{Thread: "main", Base: 2, Kind: "handoff", Text: "broadcast"})
	publish(t, agent, Publish{Thread: "main", Base: 3, Kind: "message", Text: "done"})
	publish(t, agent, Publish{Thread: "export", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "on it"})
	publish(t, agent, Publish{Thread: "docs", Base: 1, Kind: "ack", HandoffRev: 1, Status: "declined", Text: "no access"})
	completion := Publish{Thread: "export", Base: 2, Kind: "ack", HandoffRev: 1, Status: "completed", Text: "verified"}
	proposal, err := agent.Propose(ctx, completion)
	if err != nil {
		t.Fatal(err)
	}
	v := desktopView(t, reader, page)
	b := v.Board
	if b.Workloads["claude"] != (Workload{Pending: 1, Accepted: 1, Results: 1}) || b.Workloads["external"] != (Workload{Pending: 1}) {
		t.Fatal("draft or unrelated post affected workload", b.Workloads)
	}
	if v.Entries != nil || v.Tracking.Handoffs != nil || v.Inbox.Items != nil || v.Inbox.Waiting != 3 || v.Inbox.Results != 1 || v.Inbox.New != 8 ||
		v.Pending != 1 || !slices.Equal(b.Recipients, []string{"claude", "external"}) || b.Pending.Total != 2 || b.Accepted.Total != 1 || b.Results.Total != 1 {
		t.Fatal(v, b)
	}
	if p := b.Pending.Cards; len(p) != 2 || p[0].To != "external" || p[0].Excerpt != strings.Repeat("好", 180) || p[1].Thread != "main" || p[1].Report != "" {
		t.Fatal(p)
	}
	if c := b.Accepted.Cards[0]; c.Thread != "export" || c.Rev != 1 || c.UpdatedRev != 2 || c.Excerpt != "export brief" || c.Report != "on it" {
		t.Fatal(c)
	}
	if c := b.Results.Cards[0]; c.Thread != "docs" || c.Status != "declined" || c.Reviewed {
		t.Fatal(c)
	}
	meta, err := reader.ReadActivity(ctx, "main", false, &page)
	if err != nil || meta.Board.Accepted.Cards[0].Report != "" || meta.Board.Pending.Cards[0].Excerpt != "" {
		t.Fatal(meta, err)
	}
	var tables int
	if err := user.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='desktop_marks'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("polling created desktop state", tables, err)
	}
	drafts, err := agent.Drafts(ctx, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Resolve(ctx, drafts[0], &completion.Text); err != nil {
		t.Fatal(err)
	}
	v = desktopView(t, reader, page)
	if v.Pending != 0 || v.Board.Accepted.Total != 0 || v.Board.Results.Total != 2 || v.Board.Results.Cards[0].Report != "verified" {
		t.Fatal(v.Board)
	}
	if err := user.ReviewResult(ctx, "export", 1, 3); err != nil {
		t.Fatal(err)
	}
	if b := desktopView(t, reader, page).Board; b.Results.Total != 1 || b.Results.Cards[0].Thread != "docs" {
		t.Fatal(b)
	}
	page.Board = &BoardQuery{Thread: "export", To: "claude", IncludeReviewed: true}
	v = desktopView(t, reader, page)
	if v.Board.Workloads["claude"] != (Workload{Pending: 1, Results: 1}) || v.Board.Workloads["external"].Pending != 1 {
		t.Fatal("filters or reviewed results affected workload", v.Board.Workloads)
	}
	if v.Inbox.Waiting != 2 || v.Inbox.Results != 1 || v.Inbox.New != 9 || v.Board.Pending.Total != 0 || v.Board.Results.Total != 1 ||
		!v.Board.Results.Cards[0].Reviewed || v.Board.Results.Cards[0].UpdatedRev != 3 || len(v.Board.Recipients) != 2 {
		t.Fatal(v, v.Board)
	}
	page.Board.Thread = "main"
	if b := desktopView(t, reader, page).Board; b.Pending.Total != 1 || b.Pending.Cards[0].To != "claude" || b.Results.Total != 0 {
		t.Fatal(b)
	}
	if desktopView(t, reader, DesktopPage{}).Board != nil || desktopView(t, reader, DesktopPage{InboxFilter: "waiting"}).Board != nil {
		t.Fatal("board loaded outside board view")
	}
}

func TestBoardIndependentPages(t *testing.T) {
	s := openTest(t, t.TempDir(), "codex")
	for i := range boardLimit + 2 {
		for _, state := range []string{"pending", "accepted", "declined"} {
			thread := fmt.Sprintf("%s-%d", state, i)
			publish(t, s, Publish{Thread: thread, Kind: "handoff", To: "codex", Text: "brief"})
			if state != "pending" {
				publish(t, s, Publish{Thread: thread, Base: 1, Kind: "ack", HandoffRev: 1, Status: state, Text: "report"})
			}
		}
	}
	page := DesktopPage{Board: &BoardQuery{}}
	b := desktopView(t, s, page).Board
	for _, lane := range []BoardLane{b.Pending, b.Accepted, b.Results} {
		if lane.Total != boardLimit+2 || len(lane.Cards) != boardLimit || lane.NextBefore != lane.Cards[boardLimit-1].ID {
			t.Fatal(lane)
		}
	}
	page.Board.AcceptedBefore = b.Accepted.NextBefore
	publish(t, s, Publish{Thread: "new", Kind: "handoff", To: "codex", Text: "new"})
	publish(t, s, Publish{Thread: "new", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "yes"})
	second := desktopView(t, s, page).Board
	if second.Workloads["codex"] != (Workload{Pending: boardLimit + 2, Accepted: boardLimit + 3, Results: boardLimit + 2}) {
		t.Fatal("workload limited to visible cards", second.Workloads)
	}
	if len(second.Accepted.Cards) != 2 || second.Accepted.Cards[0].Thread != "accepted-1" || second.Accepted.Total != boardLimit+3 ||
		second.Accepted.NextBefore != 0 || second.Pending.NextBefore != b.Pending.NextBefore || second.Results.NextBefore != b.Results.NextBefore {
		t.Fatal(second)
	}
	page.Board.PendingBefore, page.Board.ResultsBefore = b.Pending.NextBefore, b.Results.NextBefore
	last := desktopView(t, s, page).Board
	if len(last.Pending.Cards) != 2 || len(last.Results.Cards) != 2 || last.Pending.Cards[1].Thread != "pending-0" || last.Results.Cards[1].Thread != "declined-0" {
		t.Fatal(last)
	}
	for _, bad := range []DesktopPage{{Board: &BoardQuery{To: "not valid"}}, {Board: &BoardQuery{Thread: "!"}},
		{Board: &BoardQuery{ResultsBefore: -1}}, {Board: page.Board, InboxFilter: "waiting"}, {Board: page.Board, HandoffRev: -1}} {
		if _, err := s.ReadActivity(t.Context(), "main", true, &bad); err == nil {
			t.Fatal("accepted invalid board request", bad)
		}
	}
}

func TestBoardInspectorPinnedAcrossUpdates(t *testing.T) {
	ctx := t.Context()
	store := openTest(t, t.TempDir(), "codex")
	for _, thread := range []string{"main", "review"} {
		publish(t, store, Publish{Thread: thread, Kind: "handoff", To: "codex", Text: thread + " full brief"})
	}
	publish(t, store, Publish{Thread: "review", Base: 1, Kind: "message", Text: "unrelated"})
	page := DesktopPage{Board: &BoardQuery{Thread: "main"}, HandoffRev: 1}
	inspect := func(preview bool) Activity {
		t.Helper()
		v, err := store.ReadActivity(ctx, "review", preview, &page)
		if err != nil || len(v.Board.Pending.Cards) != 1 || v.Board.Pending.Cards[0].Thread != "main" ||
			v.Tracking.Handoffs != nil || v.LastPublished != nil || v.Board.Results.Total != 0 {
			t.Fatal(v, err)
		}
		return v
	}
	if v := inspect(true); v.Head != 2 || len(v.Entries) != 1 || v.Entries[0].Text != "review full brief" || v.Inbox.Reviewed {
		t.Fatal(v)
	}
	publish(t, store, Publish{Thread: "review", Base: 2, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "yes"})
	report := strings.Repeat("evidence ", 80)
	publish(t, store, Publish{Thread: "review", Base: 3, Kind: "ack", HandoffRev: 1, Status: "completed", Text: report})
	if v := inspect(true); len(v.Entries) != 3 || v.Entries[1].Status != "accepted" || v.Entries[2].Text != report || v.Board.Workloads["codex"].Results != 1 {
		t.Fatal(v)
	}
	if err := store.ReviewResult(ctx, "review", 1, 4); err != nil {
		t.Fatal(err)
	}
	if v := inspect(false); !v.Inbox.Reviewed || v.Inbox.New != 5 || v.Board.Workloads["codex"].Results != 0 ||
		len(v.Entries) != 3 || v.Entries[0].Text != "" || v.Entries[2].Text != "" {
		t.Fatal(v)
	}
	for _, rev := range []int64{2, 3, 4, 5} {
		page.HandoffRev = rev
		if _, err := store.ReadActivity(ctx, "review", true, &page); err == nil {
			t.Fatal("inspected a non-handoff", rev)
		}
	}
}
