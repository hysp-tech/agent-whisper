package whisper

import (
	"fmt"
	"testing"
)

func TestActivity(t *testing.T) {
	ctx, space := t.Context(), t.TempDir()
	writer := openTest(t, space, "claude")
	reader, err := Open(space, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err := reader.Activity(ctx, "not valid", false); err == nil {
		t.Fatal("accepted invalid thread")
	}
	for i := range 7 {
		_, err := writer.Publish(ctx, Publish{Thread: "main", Base: int64(i), Kind: "message", Text: fmt.Sprint(i + 1)})
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 4 {
		_, err := writer.Propose(ctx, Publish{Thread: "elsewhere", Kind: "handoff", To: "cursor", Text: "private"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := writer.Publish(ctx, Publish{Thread: "elsewhere", Kind: "decision", Text: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{false, true} {
		a, err := reader.Activity(ctx, "main", preview)
		if err != nil || a.Head != 7 || len(a.Entries) != 5 || a.Pending != 4 || len(a.Drafts) != 3 {
			t.Fatal(a, err)
		}
		for i, e := range a.Entries {
			text := ""
			if preview {
				text = fmt.Sprint(i + 3)
			}
			if e.Thread != "main" || e.Rev != int64(i+3) || e.Text != text {
				t.Fatal(e)
			}
		}
		for i, d := range a.Drafts {
			if d.ID != int64(4-i) || d.Thread != "elsewhere" || d.Base != 0 || d.Head != 1 || d.Agent != "claude" || d.To != "cursor" {
				t.Fatal(d)
			}
		}
	}
}

func TestFocusedHandoff(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a, b := openTest(t, dir, "user"), openTest(t, dir, "claude")
	for _, thread := range []string{"main", "other"} {
		publish(t, a, Publish{Thread: thread, Kind: "handoff", To: "claude", Text: thread})
	}
	publish(t, b, Publish{Thread: "other", Base: 1, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "unrelated"})
	publish(t, a, Publish{Thread: "main", Base: 1, Kind: "handoff", Text: "broadcast"})
	publish(t, b, Publish{Thread: "main", Base: 2, Kind: "message", Text: "done"})
	for i := int64(3); i < 30; i++ {
		publish(t, a, Publish{Thread: "main", Base: i, Kind: "handoff", To: "claude", Text: "more work"})
	}
	publish(t, b, Publish{Thread: "main", Base: 30, Kind: "ack", HandoffRev: 4, Status: "accepted", Text: "another task"})
	publish(t, b, Publish{Thread: "main", Base: 31, Kind: "ack", HandoffRev: 1, Status: "declined", Text: "no access"})
	publish(t, b, Publish{Thread: "main", Base: 32, Kind: "message", Text: "other"})
	reader, err := Open(dir, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, rev := range []int64{-1, 2, 3, 32, 50} {
		if _, err := reader.ReadActivity(ctx, "main", true, &DesktopPage{HandoffRev: rev}); err == nil {
			t.Fatal("not a targeted handoff", rev)
		}
	}
	for _, preview := range []bool{false, true} {
		v, err := reader.ReadActivity(ctx, "main", preview, &DesktopPage{HandoffRev: 1, Before: 3, HandoffsBefore: 25})
		if err != nil || v.Head != 33 || len(v.Entries) != 2 || v.Entries[0].Rev != 1 || v.Entries[1].Rev != 32 || v.Entries[1].Status != "declined" {
			t.Fatal(v, err)
		}
		if preview && (len(v.Briefs) != 8 || v.Briefs[24] != "more work") || !preview && v.Briefs != nil {
			t.Fatal(v.Briefs)
		}
		if preview && (v.Entries[0].Text != "main" || v.Entries[1].Text != "no access") || !preview && (v.Entries[0].Text != "" || v.Entries[1].Text != "") {
			t.Fatal(v.Entries)
		}
	}
}
