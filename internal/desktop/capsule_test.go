package desktop

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hysp-tech/ghostplex/internal/sac"
)

func TestCapsuleHistory(t *testing.T) {
	s, store := fixture(t)
	ctx := t.Context()
	for i := 1; i <= 26; i++ {
		p := sac.Publish{Thread: "intro", Base: int64(i - 1), Kind: "message", Text: fmt.Sprintf("post-%02d", i)}
		if i == 3 {
			p.Kind, p.To, p.Text = "handoff", "research-bot", "unique brief"
		}
		if _, err := store.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Publish(ctx, sac.Publish{Thread: "other", Kind: "message", Text: "other thread"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Propose(ctx, sac.Publish{Thread: "intro", Base: 26, Kind: "message", Text: "private draft"}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer(t, s.project.Space, "user").SaveThread(ctx, "intro", sac.ThreadSettings{Description: "local metadata"}, false, nil); err != nil {
		t.Fatal(err)
	}
	r := request{Action: "capsulePreview", Thread: "intro", To: "research-bot", Base: 26, DesktopPage: sac.DesktopPage{HandoffRev: 3}}
	preview := func(mode string, count int) string {
		t.Helper()
		r.Mode = mode
		data, err := s.handle(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		p := data.(capsulePreview)
		if p.Count != count || strings.Count(p.Text, "unique brief") != 1 {
			t.Fatal(p)
		}
		for _, private := range []string{"private draft", "local metadata", "other thread", s.project.Space, s.project.Root} {
			if strings.Contains(p.Text, private) {
				t.Fatal("leaked", private)
			}
		}
		return p.Text
	}
	if text := preview("recent", 5); strings.Contains(text, "post-21") || !strings.Contains(text, "post-22") {
		t.Fatal(text)
	}
	if text := preview("full", 25); !strings.Contains(text, "post-01") || !strings.Contains(text, "post-26") {
		t.Fatal(text)
	}
	r.Revisions = []int64{26, 1}
	if text := preview("selected", 2); strings.Contains(text, "post-02") || strings.Index(text, "post-01") > strings.Index(text, "post-26") {
		t.Fatal(text)
	}
	r.Background = "extra notes"
	if text := preview("brief", 0); !strings.Contains(text, "extra notes") || strings.Contains(text, "post-26") {
		t.Fatal(text)
	}
	r.Mode = "selected"
	r.Revisions = []int64{27}
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("selected future post")
	}
	r.Action = "capsulePosts"
	r.Before = 7
	posts, err := s.handle(ctx, r)
	if err != nil || len(posts.([]sac.Entry)) != 6 || posts.([]sac.Entry)[0].Rev != 1 {
		t.Fatal(posts, err)
	}
}

func TestCapsuleWithoutMCP(t *testing.T) {
	s, store := fixture(t)
	ctx := t.Context()
	assign := request{Mode: "capsule", Thread: "ideas", To: "research-bot", Objective: "Pick up where we left off"}
	for _, to := range []string{"local", "user", "-invalid", "muse"} {
		bad := assign
		bad.To = to
		if _, err := s.assign(ctx, bad); err == nil {
			t.Fatal("unexpected capsule recipient", to)
		}
	}
	p, err := s.assign(ctx, assign)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.inspect(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Resolve(ctx, d.Draft, &d.Draft.Text); err != nil {
		t.Fatal(err)
	}
	r := request{Action: "capsulePreview", Mode: "recent", Thread: "ideas", To: assign.To, Base: 1, DesktopPage: sac.DesktopPage{HandoffRev: 1}}
	data, err := s.handle(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	preview := data.(capsulePreview)
	if preview.Warning == "" {
		t.Fatal("missing background warning")
	}
	_, form, ok := strings.Cut(preview.Text, "\n\nGhostPlex Reply v1\n")
	if !ok {
		t.Fatal(preview)
	}
	header, _, _ := strings.Cut(form, "\nStatus:")
	raw := "GhostPlex Reply v1\n" + header + "\nStatus: declined\nReason: Need project details."
	r.Action, r.Mode, r.Status, r.Text = "capsuleReply", "structured", "accepted", &raw
	bad := r
	bad.To = "codex"
	if _, err = s.handle(ctx, bad); err == nil {
		t.Fatal("wrong agent")
	}
	result, err := s.handle(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	review, err := s.inspect(ctx, result.(sac.Proposal).ID)
	if err != nil || review.Head != 1 || review.Draft.Agent != assign.To || review.Draft.Status != "declined" || review.Draft.Text != "[Manually relayed from Research-bot] Need project details." {
		t.Fatal(review, err)
	}
	if _, err = s.handle(ctx, r); !errors.Is(err, sac.ErrConflict) {
		t.Fatal("duplicate reply", err)
	}
	if _, err = store.Publish(ctx, sac.Publish{Thread: r.Thread, Kind: "message", Base: 1, Text: "update"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.handle(ctx, r); !errors.Is(err, sac.ErrConflict) {
		t.Fatal("stale base", err)
	}
	r.Base = 2
	if _, err = s.handle(ctx, r); err == nil {
		t.Fatal("imported response to older capsule")
	}
	if n, err := store.DraftCount(ctx); n != 1 || err != nil {
		t.Fatal(n, err)
	}
}

func TestCapsuleSelectionLimits(t *testing.T) {
	s, store := fixture(t)
	ctx := t.Context()
	r := request{Action: "capsulePreview", Mode: "full", Thread: "long", To: "analyst", DesktopPage: sac.DesktopPage{HandoffRev: 1}}
	publish := func(kind, to string) {
		t.Helper()
		if _, err := store.Publish(ctx, sac.Publish{Thread: r.Thread, Kind: kind, To: to, Text: "example", Base: r.Base}); err != nil {
			t.Fatal(err)
		}
		r.Base++
	}
	publish("handoff", r.To)
	for r.Base < 200 {
		publish("message", "")
	}
	if data, err := s.handle(ctx, r); err != nil || data.(capsulePreview).Count != 199 {
		t.Fatal("full thread at limit", err)
	}
	publish("message", "")
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("silently truncated full thread")
	}
	r.Mode = "selected"
	for rev := int64(2); rev <= r.Base; rev++ {
		r.Revisions = append(r.Revisions, rev)
	}
	if data, err := s.handle(ctx, r); err != nil || data.(capsulePreview).Count != 200 {
		t.Fatal("explicit selection at limit", err)
	}
	publish("message", "")
	r.Revisions = append(r.Revisions, r.Base)
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("oversized selection")
	}
	r.Mode = "brief"
	r.Background = strings.Repeat("é", 2049)
	if _, err := s.handle(ctx, r); err == nil {
		t.Fatal("oversized background")
	}
}
