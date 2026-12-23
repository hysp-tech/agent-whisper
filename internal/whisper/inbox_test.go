package whisper

import (
	"reflect"
	"testing"
)

func desktopView(t *testing.T, s *Store, page DesktopPage) Activity {
	t.Helper()
	v, err := s.ReadActivity(t.Context(), "main", true, &page)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestInboxAcrossThreads(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	user, agent := openTest(t, dir, "user"), openTest(t, dir, "claude")
	reader, err := Open(dir, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, thread := range []string{"main", "export", "tests"} {
		publish(t, user, Publish{Thread: thread, Kind: "handoff", To: "claude", Text: thread + " brief"})
	}
	publish(t, user, Publish{Thread: "tests", Base: 1, Kind: "handoff", Text: "broadcast"})
	publish(t, agent, Publish{Thread: "tests", Base: 2, Kind: "message", Text: "done"})
	publish(t, agent, Publish{Thread: "main", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "on it"})
	publish(t, agent, Publish{Thread: "export", Base: 1, Kind: "ack", HandoffRev: 1, Status: "declined", Text: "no access"})
	completion := Publish{Thread: "main", Base: 2, Kind: "ack", HandoffRev: 1, Status: "completed", Text: "verified"}
	if _, err := agent.Propose(ctx, completion); err != nil {
		t.Fatal(err)
	}
	waiting := DesktopPage{InboxFilter: "waiting"}
	results := DesktopPage{InboxFilter: "results"}
	focus := DesktopPage{HandoffRev: 1}
	v := desktopView(t, reader, waiting)
	b := v.Inbox
	if v.Pending != 1 || len(v.Entries) != 0 || b.New != 7 || b.Waiting != 2 || b.Results != 1 || len(b.Items) != 2 ||
		b.Items[0].Thread != "main" || b.Items[0].Status != "accepted" || b.Items[0].Report != "on it" || b.Items[1].Status != "pending" {
		t.Fatal(v)
	}
	if v := desktopView(t, reader, focus); v.Inbox.Items != nil || v.Inbox.Reviewed || v.Inbox.New != 7 {
		t.Fatal(v)
	}
	var n int
	if err := user.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='desktop_marks'`).Scan(&n); err != nil || n != 0 {
		t.Fatal("polling created desktop state", n, err)
	}
	publish(t, agent, completion)
	before, err := reader.Find(ctx, Find{})
	if err != nil {
		t.Fatal(err)
	}
	for _, filter := range []string{"new", "waiting", "results"} {
		v, err := reader.ReadActivity(ctx, "main", false, &DesktopPage{InboxFilter: filter})
		if err != nil || len(v.Inbox.Items) == 0 {
			t.Fatal(v, err)
		}
		for _, i := range v.Inbox.Items {
			if i.Excerpt != "" || i.Report != "" {
				t.Fatal(i)
			}
		}
	}
	if err := user.MarkSeen(ctx, map[string]int64{"main": 3, "tests": 3, "export": 2}); err != nil {
		t.Fatal(err)
	}
	b = desktopView(t, reader, results).Inbox
	if b.New != 0 || b.Waiting != 1 || b.Results != 2 || len(b.Items) != 2 || b.Items[0].Excerpt != "main brief" ||
		b.Items[0].UpdatedRev != 3 || b.Items[0].Report != "verified" || b.Items[1].Status != "declined" {
		t.Fatal(b)
	}
	if reader.ReviewResult(ctx, "main", 1, 3) == nil || user.ReviewResult(ctx, "main", 1, 2) == nil ||
		user.ReviewResult(ctx, "main", 2, 3) == nil || user.ReviewResult(ctx, "tests", 1, 3) == nil || user.ReviewResult(ctx, "main", 0, 3) == nil {
		t.Fatal("accepted an invalid review")
	}
	for range 2 {
		if err := user.ReviewResult(ctx, "main", 1, 3); err != nil {
			t.Fatal(err)
		}
	}
	if b := desktopView(t, reader, results).Inbox; b.Results != 1 || len(b.Items) != 1 || b.Items[0].Thread != "export" {
		t.Fatal(b)
	}
	if v := desktopView(t, reader, focus); !v.Inbox.Reviewed || v.Head != 3 || v.Tracking.Handoffs[0].Status != "completed" || v.Pending != 1 {
		t.Fatal(v)
	}
	if after, err := reader.Find(ctx, Find{}); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("shared history changed", after, err)
	}
}

func TestInboxPagingAndPinnedMarks(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := openTest(t, dir, "claude")
	for i := range 23 {
		publish(t, s, Publish{Thread: "main", Base: int64(i), Kind: "handoff", To: "codex", Text: "brief"})
	}
	publish(t, s, Publish{Thread: "other", Kind: "message", Text: "elsewhere"})
	page := DesktopPage{InboxFilter: "new"}
	b := desktopView(t, s, page).Inbox
	if b.New != 24 || len(b.Items) != 20 || b.Items[0].Thread != "other" || b.NextBefore == 0 {
		t.Fatal(b)
	}
	page.InboxBefore = b.NextBefore
	publish(t, s, Publish{Thread: "main", Base: 23, Kind: "message", Text: "arrived during review"})
	if b := desktopView(t, s, page).Inbox; b.New != 25 || len(b.Items) != 4 || b.Items[0].Rev != 4 || b.NextBefore != 0 {
		t.Fatal(b)
	}
	page = DesktopPage{InboxFilter: "waiting"}
	b = desktopView(t, s, page).Inbox
	if b.Waiting != 23 || len(b.Items) != 20 || b.NextBefore == 0 {
		t.Fatal(b)
	}
	page.InboxBefore = b.NextBefore
	if b := desktopView(t, s, page).Inbox; len(b.Items) != 3 || b.Items[2].Rev != 1 {
		t.Fatal(b)
	}
	for _, bad := range []DesktopPage{{InboxFilter: "bogus"}, {InboxBefore: -1}} {
		if _, err := s.ReadActivity(ctx, "main", true, &bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []map[string]int64{nil, {"main": 0}, {"invalid name": 1}, {"main": 23, "other": 2}} {
		if s.MarkSeen(ctx, bad) == nil || desktopView(t, s, DesktopPage{}).Inbox.New != 25 {
			t.Fatal("bad mark or partial batch", bad)
		}
	}
	if err := s.MarkSeen(ctx, map[string]int64{"main": 23, "other": 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkSeen(ctx, map[string]int64{"main": 4}); err != nil {
		t.Fatal(err)
	}
	reader, err := Open(dir, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if reader.MarkSeen(ctx, map[string]int64{"main": 24}) == nil {
		t.Fatal("read-only mark")
	}
	v := desktopView(t, reader, DesktopPage{InboxFilter: "new"})
	if v.Threads[0].Seen != 23 || v.Inbox.New != 1 || len(v.Inbox.Items) != 1 || v.Inbox.Items[0].Rev != 24 || v.Inbox.Waiting != 23 {
		t.Fatal(v)
	}
}
