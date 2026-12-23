package follow

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func TestPickupNotices(t *testing.T) {
	cfg, sender := project(t)
	cfg.Managed = true
	ctx := t.Context()
	post := func(s *whisper.Store, p whisper.Publish) {
		t.Helper()
		p.Text = "PRIVATE CROSS-THREAD BODY"
		if _, err := s.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	post(sender, whisper.Publish{Thread: "audit", Kind: "handoff", To: cfg.Agent})
	post(sender, whisper.Publish{Thread: "unrelated", Kind: "handoff", To: "gemini"})
	if got := fire(t, cfg, "one", ""); got != "" {
		t.Fatal(got)
	}
	cfg.Pickup = true
	appendTo(t, sender, cfg.Thread, 0, "followed entry")
	if err := Run(ctx, cfg, strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"one"}`), brokenPipe{}); err == nil {
		t.Fatal("expected failed write")
	}
	got := fire(t, cfg, "one", "")
	if !strings.Contains(got, "incoming from codex: audit handoff r1, pending at r1") || !strings.Contains(got, "Ask the user") || !strings.Contains(got, "followed entry") || strings.Contains(got, "PRIVATE") || strings.Contains(got, "unrelated") || strings.Contains(got, "Whisper[") {
		t.Fatal(got)
	}
	if again := fire(t, cfg, "one", ""); again != "" {
		t.Fatal(again)
	}
	if fresh := fire(t, cfg, "two", ""); fresh != got {
		t.Fatal(fresh)
	}
	other := cfg
	other.Agent = "codex"
	if first := fire(t, other, "one", ""); strings.Contains(first, "queue") {
		t.Fatal(first)
	}
	recipient, err := whisper.Open(cfg.Space, cfg.Agent, false)
	if err != nil {
		t.Fatal(err)
	}
	defer recipient.Close()
	ack := whisper.Publish{Thread: "audit", Kind: "ack", Base: 1, HandoffRev: 1, Status: "accepted"}
	post(recipient, ack)
	if notice := fire(t, cfg, "one", ""); !strings.Contains(notice, "accepted at r2") || strings.Contains(notice, "PRIVATE") {
		t.Fatal(notice)
	}
	if got := fire(t, other, "one", ""); got != "" {
		t.Fatal(got)
	}
	ack.Base, ack.Status = 2, "completed"
	post(recipient, ack)
	if got := fire(t, cfg, "one", ""); got != "" {
		t.Fatal(got)
	}
	if notice := fire(t, other, "one", ""); !strings.Contains(notice, "results from claude: audit handoff r1, completed at r3") || strings.Contains(notice, "PRIVATE") {
		t.Fatal(notice)
	}
	if got := fire(t, other, "one", ""); got != "" {
		t.Fatal(got)
	}
}

func TestPickupPagesAndBudget(t *testing.T) {
	cfg, sender := project(t)
	cfg.Managed, cfg.Pickup = true, true
	if got := fire(t, cfg, "existing", ""); got != "" {
		t.Fatal(got)
	}
	for i := range 7 {
		thread := fmt.Sprintf("job%d%s", i, strings.Repeat("x", 60))
		if _, err := sender.Publish(t.Context(), whisper.Publish{Thread: thread, Kind: "handoff", To: cfg.Agent, Text: strings.Repeat("z", 4096)}); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Checkpoints = true
	appendTo(t, sender, cfg.Thread, 0, strings.Repeat("y", 4096))
	first := fire(t, cfg, "existing", "")
	marker(t, first)
	if strings.Count(first, "incoming from") != 5 || !strings.Contains(first, "job0") || !strings.Contains(first, "More queue updates") || strings.Contains(first, "job5") || !strings.Contains(first, strings.Repeat("y", 4096)) || strings.Contains(first, "zzz") {
		t.Fatal(first)
	}
	second := fire(t, cfg, "existing", "")
	if strings.Count(second, "incoming from") != 2 || !strings.Contains(second, "job6") || strings.Contains(second, "yyy") {
		t.Fatal(second)
	}
	latest := fire(t, cfg, "fresh", "")
	if strings.Count(latest, "incoming from") != 5 || strings.Contains(latest, "job0") || !strings.Contains(latest, "job6") || !strings.Contains(latest, "Older items omitted") {
		t.Fatal(latest)
	}
	cfg.Checkpoints = false
	if got := fire(t, cfg, "fresh", ""); got != "" {
		t.Fatal(got)
	}
}
