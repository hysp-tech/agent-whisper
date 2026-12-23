package whisper

import (
	"errors"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/localdb"
)

func publish(t *testing.T, s *Store, p Publish) Entry {
	t.Helper()
	e, err := s.Publish(t.Context(), p)
	if err != nil {
		t.Fatal(p, err)
	}
	return e
}

func TestAcknowledgements(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a, b := openTest(t, dir, "claude"), openTest(t, dir, "codex")
	for i, p := range []Publish{
		{Kind: "handoff", To: "codex"}, {Kind: "handoff", To: "codex"}, {Kind: "handoff"}, {Kind: "message"},
	} {
		p.Thread, p.Base, p.Text = "main", int64(i), "accepted"
		publish(t, a, p)
	}
	publish(t, a, Publish{Thread: "other", Kind: "handoff", To: "cursor", Text: "different recipient"})
	bad := func(s *Store, p Publish) {
		t.Helper()
		if _, err := s.Publish(ctx, p); err == nil {
			t.Fatal("published invalid acknowledgement", p)
		}
		if _, err := s.Propose(ctx, p); err == nil {
			t.Fatal("proposed invalid acknowledgement", p)
		}
	}
	accept := Publish{Thread: "main", Base: 4, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "report"}
	bad(a, accept)
	for _, change := range []func(*Publish){
		func(p *Publish) { p.Thread, p.Base = "other", 1 },
		func(p *Publish) { p.HandoffRev = 0 }, func(p *Publish) { p.HandoffRev = 3 },
		func(p *Publish) { p.HandoffRev = 4 }, func(p *Publish) { p.HandoffRev = 5 },
		func(p *Publish) { p.Status = "" }, func(p *Publish) { p.Status = "pending" },
		func(p *Publish) { p.Status = "completed" }, func(p *Publish) { p.To = "claude" },
		func(p *Publish) { p.Kind = "message" }, func(p *Publish) { p.Kind = "handoff" },
	} {
		p := accept
		change(&p)
		bad(b, p)
	}
	if count, err := a.DraftCount(ctx); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	first := publish(t, b, accept)
	if first.Rev != 5 || first.HandoffRev != 1 || first.Status != "accepted" {
		t.Fatal(first)
	}
	decline := accept
	decline.Status = "declined"
	// A different link or status with the same text isn't an identical retry.
	for _, p := range []Publish{decline, {Thread: "main", Base: 4, Kind: "ack", HandoffRev: 2, Status: "accepted", Text: "report"}} {
		if _, err := b.Publish(ctx, p); !errors.Is(err, ErrConflict) {
			t.Fatal(p, err)
		}
	}
	decline.Base = 5
	bad(b, decline)
	decline.HandoffRev = 2
	publish(t, b, decline)
	complete := accept
	complete.Base, complete.Status = 6, "completed"
	publish(t, b, complete)
	complete.Base = 7
	bad(b, complete)
	complete.HandoffRev = 2
	bad(b, complete)
	if retry := publish(t, b, accept); retry != first {
		t.Fatal(retry)
	}
	page, err := a.Handoffs(ctx, HandoffQuery{Thread: "main"})
	if err != nil || len(page.Handoffs) != 2 || page.Handoffs[0] != (Handoff{2, "claude", "codex", "declined", 6}) || page.Handoffs[1] != (Handoff{1, "claude", "codex", "completed", 7}) {
		t.Fatal(page, err)
	}
}

func TestHandoffPagingAndReview(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a, b := openTest(t, dir, "claude"), openTest(t, dir, "codex")
	for i := range 8 {
		to := "codex"
		if i == 2 {
			to = "cursor"
		}
		publish(t, a, Publish{Thread: "main", Base: int64(i), Kind: "handoff", To: to, Text: "handoff"})
	}
	for _, q := range []HandoffQuery{{Thread: ""}, {Thread: "main", To: "!"}, {Thread: "main", Before: -1}, {Thread: "main", Status: "open"}} {
		if _, err := b.Handoffs(ctx, q); err == nil {
			t.Fatal(q)
		}
	}
	query := HandoffQuery{Thread: "main", To: "codex", Status: "pending"}
	page, err := b.Handoffs(ctx, query)
	if err != nil || len(page.Handoffs) != 5 || page.NextBefore != 4 {
		t.Fatal(page, err)
	}
	query.Before = page.NextBefore
	ack := Publish{Thread: "main", Base: 8, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "private draft"}
	var drafts []Draft
	for range 2 {
		prop, err := b.Propose(ctx, ack)
		if err != nil {
			t.Fatal(err)
		}
		d, err := a.Drafts(ctx, prop.ID)
		if err != nil || len(d) != 1 || d[0].Publish != ack {
			t.Fatal(d, err)
		}
		drafts = append(drafts, d[0])
	}
	page, err = a.Handoffs(ctx, query)
	if err != nil || len(page.Handoffs) != 2 || page.NextBefore != 0 || page.Handoffs[1].Rev != 1 {
		t.Fatal(page, err)
	}
	for i := range 2 {
		forged := drafts[0]
		if i == 0 {
			forged.Status = "declined"
		} else {
			forged.HandoffRev = 2
		}
		if _, err := a.Resolve(ctx, forged, &ack.Text); err == nil {
			t.Fatal("changed ack approved")
		}
	}
	edit := "reviewed"
	e, err := a.Resolve(ctx, drafts[0], &edit)
	if err != nil || e.Rev != 9 || e.Text != edit || e.Status != "accepted" || e.Agent != "codex" || e.HandoffRev != 1 {
		t.Fatal(e, err)
	}
	if _, err := a.Resolve(ctx, drafts[1], &edit); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if n, err := a.DraftCount(ctx); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	page, err = a.Handoffs(ctx, query)
	if err != nil || len(page.Handoffs) != 1 || page.Handoffs[0].Rev != 2 {
		t.Fatal(page, err)
	}
	query.Status = "accepted"
	page, err = a.Handoffs(ctx, query)
	if err != nil || len(page.Handoffs) != 1 || page.Handoffs[0].UpdatedRev != 9 {
		t.Fatal(page, err)
	}
}

func TestLegacyReaderAndConcurrentUpgrade(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db, err := localdb.Open(dir, "context.sqlite", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV0 + `;
		INSERT INTO entries(thread,rev,agent,kind,recipient,body) VALUES('main',1,'claude','handoff','codex','original');
		INSERT INTO drafts(thread,base,agent,kind,recipient,body) VALUES('main',1,'codex','message','','keep');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	legacy, err := Open(dir, "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if q, err := legacy.Queue(ctx, QueueQuery{Lane: "incoming"}); err != nil || len(q.Items) != 1 || q.Items[0].Status != "pending" {
		t.Fatal(q, err)
	}
	reader, err := Open(dir, "cursor", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	view, err := reader.Activity(ctx, "main", false, "claude")
	if err != nil || view.Head != 1 || view.Entries[0].Text != "" || view.LastPublished["claude"].Rev != 1 || len(view.Drafts) != 1 || view.Tracking.Handoffs[0].Status != "pending" {
		t.Fatal(view, err)
	}
	if m, err := reader.Find(ctx, Find{}); err != nil || len(m.Entries) != 1 || m.Entries[0].Text != "original" {
		t.Fatal(m, err)
	}
	if v, err := reader.ReadActivity(ctx, "main", true, &DesktopPage{HandoffRev: 1}); err != nil || len(v.Entries) != 1 || v.Entries[0].Text != "original" {
		t.Fatal(v, err)
	}
	if b := desktopView(t, reader, DesktopPage{Board: &BoardQuery{}}).Board; b.Pending.Total != 1 || b.Pending.Cards[0].Excerpt != "original" {
		t.Fatal(b)
	}
	for _, filter := range []string{"new", "waiting", "results"} {
		box := desktopView(t, reader, DesktopPage{InboxFilter: filter}).Inbox
		if box.New != 1 || box.Waiting != 1 || box.Results != 0 || (filter != "results" && len(box.Items) != 1) {
			t.Fatal(box)
		}
	}
	var v int
	if err := reader.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 0 {
		t.Fatal(v, err)
	}
	ready := make(chan error, 3)
	for range 3 {
		go func() {
			s, err := Open(dir, "codex", false)
			if err == nil {
				s.Close()
			}
			ready <- err
		}()
	}
	for range 3 {
		if err := <-ready; err != nil {
			t.Fatal(err)
		}
	}
	writer := openTest(t, dir, "codex")
	if drafts, err := writer.Drafts(ctx, 1); err != nil || len(drafts) != 1 || drafts[0].Text != "keep" {
		t.Fatal(drafts, err)
	}
	ack := Publish{Thread: "main", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "taking this"}
	if _, err := reader.Publish(ctx, ack); err == nil {
		t.Fatal("read-only publish")
	}
	if _, err := reader.Propose(ctx, ack); err == nil {
		t.Fatal("read-only propose")
	}
	published := publish(t, writer, ack)
	page, err := reader.Resume(ctx, Resume{Thread: "main"})
	if err != nil || len(page.Entries) != 2 || page.Entries[1] != published {
		t.Fatal(page, err)
	}
	h, err := reader.Handoffs(ctx, HandoffQuery{Thread: "main"})
	if err != nil || len(h.Handoffs) != 1 || h.Handoffs[0].Status != "accepted" {
		t.Fatal(h, err)
	}
}

func TestCompetingAcknowledgements(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	sender := openTest(t, dir, "claude")
	publish(t, sender, Publish{Thread: "main", Kind: "handoff", To: "codex", Text: "Review"})
	// Two sessions under the same label see the same pending handoff.
	start, results := make(chan struct{}), make(chan error, 2)
	for _, status := range []string{"accepted", "declined"} {
		s := openTest(t, dir, "codex")
		go func() {
			<-start
			_, err := s.Publish(ctx, Publish{Thread: "main", Base: 1, Kind: "ack", HandoffRev: 1, Status: status, Text: "report"})
			results <- err
		}()
	}
	close(start)
	wins := 0
	for range 2 {
		if err := <-results; err == nil {
			wins++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("got %d winners", wins)
	}
	view, err := sender.Activity(ctx, "main", false, "codex")
	if err != nil || view.Head != 2 || len(view.Tracking.Handoffs) != 1 || view.Tracking.Handoffs[0].Status != view.Entries[1].Status || view.LastPublished["codex"].Rev != 2 {
		t.Fatal(view, err)
	}
}
