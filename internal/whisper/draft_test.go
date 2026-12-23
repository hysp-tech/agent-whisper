package whisper

import (
	"errors"
	"testing"
)

func TestDraftIsolationAndResolution(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := openTest(t, dir, "claude")
	reviewer := openTest(t, dir, "local")
	p := Publish{Thread: "main", Kind: "handoff", To: "codex", Text: "draft only"}
	proposal, err := s.Propose(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if page, err := reviewer.Resume(ctx, Resume{Thread: p.Thread}); err != nil || page.Head != 0 || len(page.Entries) != 0 {
		t.Fatal(page, err)
	}
	if m, err := reviewer.Find(ctx, Find{}); err != nil || len(m.Entries) != 0 {
		t.Fatal(m, err)
	}
	if drafts, err := reviewer.Drafts(ctx, 0); err != nil || len(drafts) != 1 || drafts[0].Text != "" {
		t.Fatal(drafts, err)
	}
	load := func() Draft {
		t.Helper()
		drafts, err := reviewer.Drafts(ctx, proposal.ID)
		if err != nil || len(drafts) != 1 {
			t.Fatal(drafts, err)
		}
		return drafts[0]
	}
	d := load()
	if d.Publish != p || d.Agent != "claude" {
		t.Fatal(d)
	}
	forged := d
	forged.To = "cursor"
	if _, err := reviewer.Resolve(ctx, forged, &p.Text); err == nil {
		t.Fatal("accepted changed audience")
	}
	invalid := " "
	if _, err := reviewer.Resolve(ctx, d, &invalid); err == nil {
		t.Fatal("accepted blank edit")
	}
	if load() != d {
		t.Fatal("failed review lost draft")
	}
	approved := " Approved ✓  "
	e, err := reviewer.Resolve(ctx, d, &approved)
	if err != nil || e.Text != approved || e.Agent != "claude" || e.To != "codex" || e.Kind != p.Kind || e.Rev != 1 {
		t.Fatal(e, err)
	}
	if _, err := reviewer.Resolve(ctx, d, &approved); err == nil {
		t.Fatal("double approval")
	}
	if _, err := s.Propose(ctx, p); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	p.Base = 1
	proposal, err = s.Propose(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	d = load()
	if _, err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewer.Resolve(ctx, d, &p.Text); !errors.Is(err, ErrConflict) {
		t.Fatal("stale approval treated as retry", err)
	}
	if load() != d {
		t.Fatal("conflict consumed draft")
	}
	if _, err := reviewer.Resolve(ctx, d, nil); err != nil {
		t.Fatal(err)
	}
	if drafts, err := reviewer.Drafts(ctx, 0); err != nil || len(drafts) != 0 {
		t.Fatal(drafts, err)
	}
	if head, err := s.Head(ctx, p.Thread); err != nil || head != 2 {
		t.Fatal(head, err)
	}
}
