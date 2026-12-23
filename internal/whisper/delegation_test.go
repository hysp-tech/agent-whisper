package whisper

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDelegateRequiresReview(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a := openTest(t, dir, "codex")
	reader, err := Open(dir, "claude", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	d := Delegation{Thread: "csv", To: "claude", Objective: "Review export", Constraints: "No edits", Evidence: "File and line"}
	for _, change := range []func(*Delegation){
		func(d *Delegation) { d.To = "codex" }, func(d *Delegation) { d.To = "" }, func(d *Delegation) { d.To = "Bad" },
		func(d *Delegation) { d.Objective = " " }, func(d *Delegation) { d.Constraints = "\n" }, func(d *Delegation) { d.Evidence = "" },
		func(d *Delegation) { d.Thread = "!" }, func(d *Delegation) { d.Objective = strings.Repeat("x", 4096) },
		func(d *Delegation) { d.Evidence = "test\x00" },
	} {
		bad := d
		change(&bad)
		if _, err := a.Delegate(ctx, bad); err == nil {
			t.Fatal("invalid delegation accepted", bad)
		}
	}
	if _, err := reader.Delegate(ctx, Delegation{Thread: "csv", To: "codex", Objective: "review", Constraints: "read only", Evidence: "lines"}); err == nil {
		t.Fatal("read-only delegation")
	}
	if n, err := a.DraftCount(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	proposal, err := a.Delegate(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := a.Drafts(ctx, proposal.ID)
	if err != nil || len(drafts) != 1 || drafts[0].Agent != "codex" || drafts[0].Text != "Objective: Review export\nConstraints: No edits\nEvidence requested: File and line" {
		t.Fatal(drafts, err)
	}
	publish(t, a, Publish{Thread: d.Thread, Kind: "message", Text: "new constraint"})
	if _, err := a.Resolve(ctx, drafts[0], &drafts[0].Text); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := a.Delegate(ctx, d); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if q, err := reader.Queue(ctx, QueueQuery{}); err != nil || len(q.Items) != 0 {
		t.Fatal(q, err)
	}
}

func TestQueueRoutingAndPaging(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a, b, c := openTest(t, dir, "codex"), openTest(t, dir, "claude"), openTest(t, dir, "gemini")
	for i := range 7 {
		publish(t, a, Publish{Thread: fmt.Sprintf("job%d", i), Kind: "handoff", To: "claude", Text: "brief"})
	}
	publish(t, a, Publish{Thread: "broadcast", Kind: "handoff", Text: "all"})
	publish(t, b, Publish{Thread: "job0", Base: 1, Kind: "message", Text: "done"})
	publish(t, c, Publish{Thread: "job1", Base: 1, Kind: "handoff", To: "codex", Text: "second request"})
	queue := func(s *Store, q QueueQuery, count int, more bool) []QueueItem {
		t.Helper()
		page, err := s.Queue(ctx, q)
		if err != nil || page.Agent != s.agent || len(page.Items) != count || page.More != more {
			t.Fatal(page, err)
		}
		return page.Items
	}
	first := queue(b, QueueQuery{}, 5, true)
	older := queue(b, QueueQuery{Before: first[4].Cursor}, 2, false)
	for i, item := range append(first, older...) {
		if item.Thread != fmt.Sprintf("job%d", 6-i) || item.Lane != "incoming" || item.Status != "pending" || item.Rev != 1 {
			t.Fatal(item)
		}
	}
	start := int64(0)
	forward := queue(b, QueueQuery{After: &start}, 5, true)
	if last := queue(b, QueueQuery{After: &forward[4].Cursor}, 2, false); last[1] != first[0] || forward[0] != older[1] {
		t.Fatal(forward, last)
	}
	ack := Publish{Thread: "job0", Base: 2, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "yes"}
	publish(t, b, ack)
	if got := queue(b, QueueQuery{After: &first[0].Cursor}, 1, false)[0]; got.Status != "accepted" || got.UpdatedRev != 3 {
		t.Fatal(got)
	}
	queue(a, QueueQuery{Lane: "results"}, 0, false)
	ack.Base, ack.Status = 3, "completed"
	publish(t, b, ack)
	ack.Thread, ack.Base, ack.Status = "job1", 2, "declined"
	publish(t, b, ack)
	if err := a.ReviewResult(ctx, "job0", 1, 4); err != nil {
		t.Fatal(err)
	}
	results := queue(a, QueueQuery{Lane: "results"}, 2, false)
	if results[0].Thread != "job1" || results[0].Status != "declined" || results[1].Thread != "job0" || results[1].Status != "completed" || results[1].UpdatedRev != 4 {
		t.Fatal(results)
	}
	if item := queue(a, QueueQuery{Lane: "incoming"}, 1, false)[0]; item.Agent != "gemini" || item.Rev != 2 {
		t.Fatal(item)
	}
	queue(a, QueueQuery{}, 3, false)
	queue(b, QueueQuery{}, 5, false)
	queue(c, QueueQuery{}, 0, false)
	neg := int64(-1)
	for _, q := range []QueueQuery{{Lane: "all"}, {Before: -1}, {After: &neg}, {Before: 2, After: &start}} {
		if _, err := b.Queue(ctx, q); err == nil {
			t.Fatal(q)
		}
	}
}
