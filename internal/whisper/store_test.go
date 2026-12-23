package whisper

import (
	"fmt"
	"strings"
	"testing"
)

func openTest(t *testing.T, dir, agent string) *Store {
	t.Helper()
	s, err := Open(dir, agent, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestConcurrentPublishAndReplay(t *testing.T) {
	dir := t.TempDir()
	a, b := openTest(t, dir, "a"), openTest(t, dir, "b")
	ctx := t.Context()
	p := Publish{Thread: "one", Kind: "decision", Text: "Keep the header"}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, s := range []*Store{a, b} {
		go func() { <-start; _, err := s.Publish(ctx, p); results <- err }()
	}
	close(start)
	wins := 0
	for range 2 {
		if err := <-results; err == nil {
			wins++
		} else if !strings.HasPrefix(err.Error(), "revision_conflict:") {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("got %d winners", wins)
	}
	page, err := a.Resume(ctx, Resume{Thread: "one"})
	if err != nil || page.Head != 1 || len(page.Entries) != 1 {
		t.Fatal(page, err)
	}
	first := page.Entries[0]
	winner := a
	if first.Agent == "b" {
		winner = b
	}
	if _, err := b.Publish(ctx, Publish{Thread: "one", Base: 1, Kind: "message", Text: "OK"}); err != nil {
		t.Fatal(err)
	}
	if retry, err := winner.Publish(ctx, p); err != nil || retry != first {
		t.Fatal(retry, err)
	}
	p.Text = "Change the header"
	if _, err := winner.Publish(ctx, p); err == nil {
		t.Fatal("stale change accepted")
	}
}

func TestCatchUpAndIsolation(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, t.TempDir(), "writer")
	for i := range 8 {
		_, err := s.Publish(ctx, Publish{Thread: "demo", Base: int64(i), Kind: "message", Text: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
	}
	zero, five, eight := int64(0), int64(5), int64(8)
	for _, tc := range []struct {
		after *int64
		count int
		start int64
	}{{nil, 5, 4}, {&zero, 5, 1}, {&five, 3, 6}, {&eight, 0, 0}} {
		page, err := s.Resume(ctx, Resume{Thread: "demo", After: tc.after})
		if err != nil || page.Head != 8 || len(page.Entries) != tc.count {
			t.Fatal(page, err)
		}
		for i, e := range page.Entries {
			if e.Rev != tc.start+int64(i) {
				t.Fatal(e)
			}
		}
	}
	for _, tc := range []struct {
		s    *Store
		f    Find
		want int
	}{
		{s, Find{}, 5}, {s, Find{Query: "%"}, 0}, {s, Find{Agent: "other"}, 0}, {s, Find{To: "reader"}, 0},
		{openTest(t, t.TempDir(), "writer"), Find{}, 0},
	} {
		hits, err := tc.s.Find(ctx, tc.f)
		if err != nil || len(hits.Entries) != tc.want {
			t.Fatal(hits, err)
		}
	}
}

func TestInvalidPublish(t *testing.T) {
	s := openTest(t, t.TempDir(), "writer")
	for _, p := range []Publish{
		{Thread: "../other", Kind: "message", Text: "test"},
		{Thread: "demo", Kind: "message", To: "reader", Text: "test"},
		{Thread: "demo", Kind: "run", Text: "test"},
		{Thread: "demo", Kind: "message", Text: " "},
		{Thread: "demo", Kind: "message", Text: strings.Repeat("界", 1366)},
		{Thread: "demo", Kind: "message", Text: "test", Base: 10},
	} {
		if _, err := s.Publish(t.Context(), p); err == nil {
			t.Fatal(p)
		}
	}
}
