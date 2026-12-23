package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func TestIndependentSubscriptions(t *testing.T) {
	p := newProject(t)
	for _, name := range []string{"claude", "codex"} {
		if _, err := p.Connect(name, Writer, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Follow("work", false); err != nil {
		t.Fatal(err)
	}
	// Seed both opt-ins through the same plan as interactive setup.
	setup, err := p.Discover()
	if err != nil {
		t.Fatal(err)
	}
	for i := range setup.Choices {
		c := &setup.Choices[i]
		c.Selected = c.Configured()
		c.Auto = c.Selected
	}
	plan, err := setup.Plan()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range append(plan.edits, plan.binding) {
		if err := e.apply(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"claude", "codex"} {
		if err := p.SetPickup(name, true); err != nil {
			t.Fatal(err)
		}
	}
	binding := func() Binding {
		t.Helper()
		b, err := ReadBinding(p.Space)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	move := SubscriptionChange{Agent: "claude", From: "work", Follow: true, Automatic: true, Pickup: true}
	if err := p.SetSubscriptions("design", []SubscriptionChange{move}); err != nil {
		t.Fatal(err)
	}
	b := binding()
	if b.Thread != "" || b.ViewThread("") != "main" || b.ThreadFor("codex") != "work" || b.ThreadFor("claude") != "design" || b.Auto("claude") || !b.Auto("codex") || !b.PicksUp("claude") || !b.PicksUp("codex") {
		t.Fatal(b)
	}
	v, err := p.DesktopSnapshot(t.Context(), "", whisper.DesktopPage{})
	if err != nil || len(v.Threads) != 3 || len(v.Agents) != 2 || !v.Agents[0].CanFollow || !v.Agents[1].CanFollow {
		t.Fatal(v, err)
	}
	if err := p.SetSubscriptions("other", []SubscriptionChange{move}); err == nil {
		t.Fatal("stale dialog moved agent")
	}
	setup, err = p.Discover()
	if err != nil {
		t.Fatal(err)
	}
	for i := range setup.Choices {
		setup.Choices[i].Selected = setup.Choices[i].Configured()
	}
	plan, err = setup.Plan()
	if err != nil || plan.binding.after != nil || !strings.Contains(plan.Preview, "receive design") || !strings.Contains(plan.Preview, "receive work") {
		t.Fatal(plan, err)
	}
	for i := range setup.Choices {
		if setup.Choices[i].Name == "codex" {
			setup.Choices[i].Receive = false
			setup.Choices[i].Auto = false
		}
	}
	plan, err = setup.Plan()
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := decodeBinding(plan.binding.after)
	if err != nil || remaining.Thread != "design" || remaining.ThreadFor("codex") != "" || !remaining.PicksUp("claude") {
		t.Fatal(remaining, err)
	}
	pause := SubscriptionChange{Agent: "claude", From: "design", Pickup: true}
	if err := p.SetSubscriptions("design", []SubscriptionChange{pause}); err != nil {
		t.Fatal(err)
	}
	if b := binding(); b.Thread != "work" || b.Threads != nil || b.PicksUp("claude") || !b.PicksUp("codex") || !b.Auto("codex") {
		t.Fatal(b)
	}
	if err := p.SetSubscriptions("new", []SubscriptionChange{{Agent: "claude", Follow: true}}); err != nil {
		t.Fatal(err)
	}
	if b := binding(); b.Auto("claude") || b.PicksUp("claude") || b.ThreadFor("claude") != "new" {
		t.Fatal(b)
	}
	if _, err := p.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	if b := binding(); b.Thread != "main" || b.Threads != nil || len(b.Pickup)+len(b.Automatic) != 0 {
		t.Fatal(b)
	}
}

func TestSubscriptionGuards(t *testing.T) {
	p := newProject(t)
	if _, err := p.Connect("claude", Reader, false); err != nil {
		t.Fatal(err)
	}
	enable := SubscriptionChange{Agent: "claude", Follow: true}
	if err := p.SetSubscriptions("notes", []SubscriptionChange{enable}); err == nil {
		t.Fatal("enabled without installed prompt hook")
	}
	if _, err := p.Follow("main", false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.Space, bindingFile)
	before := contents(t, path)
	move := SubscriptionChange{Agent: "claude", From: "main", Follow: true}
	for _, changes := range [][]SubscriptionChange{nil, {move, move}, {move, {Agent: "cursor", Follow: true}}, {move, {Agent: "codex", Follow: true}}, {{Agent: "claude", From: "main", Pickup: true, Follow: true}}, {{Agent: "claude", From: "main"}}} {
		if err := p.SetSubscriptions("notes", changes); err == nil || contents(t, path) != before {
			t.Fatal(changes, err)
		}
	}
	if err := os.Remove(".claude/settings.local.json"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSubscriptions("notes", []SubscriptionChange{move}); err == nil {
		t.Fatal("moved without hook")
	}
	if err := p.SetSubscriptions("main", []SubscriptionChange{{Agent: "claude", From: "main"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("last subscription not removed", err)
	}
	for _, data := range []string{
		`{"thread":"main","agents":["claude"],"threads":{"claude":"work"}}`,
		`{"agents":["claude","codex"],"threads":{"claude":"work"}}`,
		`{"agents":["codex"],"threads":{"claude":"work"}}`,
		`{"agents":["claude"],"threads":{"claude":"../bad"}}`,
	} {
		if _, err := decodeBinding([]byte(data)); err == nil {
			t.Fatal(data)
		}
	}
}
