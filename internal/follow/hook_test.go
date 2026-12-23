package follow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hysp-tech/agent-whisper/internal/localdb"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func project(t *testing.T) (Config, *whisper.Store) {
	t.Helper()
	cfg := Config{Space: t.TempDir(), Agent: "claude", Thread: "export"}
	s, err := whisper.Open(cfg.Space, "codex", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return cfg, s
}

func appendTo(t *testing.T, s *whisper.Store, thread string, base int64, text string) {
	t.Helper()
	_, err := s.Publish(t.Context(), whisper.Publish{Thread: thread, Base: base, Kind: "message", Text: text})
	if err != nil {
		t.Fatal(err)
	}
}

func fire(t *testing.T, cfg Config, session, reply string) string {
	t.Helper()
	name := "UserPromptSubmit"
	if reply != "" {
		name = "Stop"
	}
	in, _ := json.Marshal(map[string]string{"hook_event_name": name, "session_id": session, "last_assistant_message": reply, "prompt": "PRIVATE PROMPT", "transcript_path": "PRIVATE PATH"})
	var out bytes.Buffer
	if err := Run(t.Context(), cfg, bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var result output
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Hook != nil {
		if name != "UserPromptSubmit" || result.Hook.Event != name || len(result.Hook.Context) > 8000 {
			t.Fatalf("bad hook output: %v", result.Hook)
		}
		return result.Hook.Context
	}
	return result.Notice
}

func marker(t *testing.T, text string) string {
	t.Helper()
	m := regexp.MustCompile(`Whisper\[[A-Z2-7]+\]: `).FindString(text)
	if m == "" {
		t.Fatalf("no marker: %s", text)
	}
	return m
}

func TestFollowReadOnly(t *testing.T) {
	cfg, s := project(t)
	for i := range 8 {
		appendTo(t, s, cfg.Thread, int64(i), fmt.Sprintf("update %d", i+1))
	}
	body := fire(t, cfg, "one", "")
	if !strings.Contains(body, "Earlier revisions omitted") || !strings.Contains(body, "update 4") || strings.Contains(body, "update 3") || strings.Contains(body, "Whisper[") {
		t.Fatal(body)
	}
	if got := fire(t, cfg, "one", ""); got != "" {
		t.Fatal(got)
	}
	if got := fire(t, cfg, "two", ""); got != body {
		t.Fatal(got)
	}
	other := cfg
	other.Agent = "other"
	if got := fire(t, other, "one", ""); got != body {
		t.Fatal(got)
	}
	other = cfg
	other.Thread = "other"
	if got := fire(t, other, "one", ""); got != "" {
		t.Fatal(got)
	}
	for i := 8; i < 15; i++ {
		appendTo(t, s, cfg.Thread, int64(i), fmt.Sprintf("update %d", i+1))
	}
	if got := fire(t, cfg, "one", ""); !strings.Contains(got, "after=13") || !strings.Contains(got, "update 9") || strings.Contains(got, "update 14") {
		t.Fatal(got)
	}
	if got := fire(t, cfg, "one", ""); !strings.Contains(got, "update 14") || !strings.Contains(got, "update 15") || strings.Contains(got, "update 13") {
		t.Fatal(got)
	}
	fire(t, cfg, "one", "Whisper[FAKE]: unwanted")
	if hits, err := s.Find(t.Context(), whisper.Find{Agent: cfg.Agent}); err != nil || len(hits.Entries) != 0 {
		t.Fatal(hits, err)
	}
}

func TestCheckpointGuards(t *testing.T) {
	cfg, s := project(t)
	cfg.Checkpoints = true
	old := marker(t, fire(t, cfg, "private-session", ""))
	m := marker(t, fire(t, cfg, "private-session", ""))
	for _, reply := range []string{old + "obsolete", m + "quoted\nordinary reply", "private reply"} {
		if got := fire(t, cfg, "private-session", reply); got != "" {
			t.Fatal(got)
		}
	}
	if got := fire(t, cfg, "private-session", m+"already closed"); got != "" {
		t.Fatal(got)
	}
	m = marker(t, fire(t, cfg, "private-session", ""))
	if got := fire(t, cfg, "different", m+"wrong session"); got != "" {
		t.Fatal(got)
	}
	reader := cfg
	reader.Checkpoints = false
	if got := fire(t, reader, "private-session", m+"disabled"); got != "" {
		t.Fatal(got)
	}
	appendTo(t, s, cfg.Thread, 0, "new work")
	if got := fire(t, cfg, "private-session", m+"obsolete"); !strings.Contains(got, "not published") {
		t.Fatal(got)
	}
	m = marker(t, fire(t, cfg, "private-session", ""))
	if got := fire(t, cfg, "private-session", m+strings.Repeat("x", 1025)); !strings.Contains(got, "skipped") {
		t.Fatal(got)
	}
	m = marker(t, fire(t, cfg, "private-session", ""))
	reply := "PRIVATE REPLY\n" + m + "Finished locally.\n"
	if got := fire(t, cfg, "private-session", reply); !strings.Contains(got, "revision 2") {
		t.Fatal(got)
	}
	if got := fire(t, cfg, "private-session", reply); got != "" {
		t.Fatal(got)
	}
	if got := fire(t, cfg, "private-session", ""); strings.Contains(got, "Finished locally") {
		t.Fatal(got)
	}
	page, err := s.Resume(t.Context(), whisper.Resume{Thread: cfg.Thread})
	if err != nil || page.Head != 2 || page.Entries[1].Text != "Finished locally." || page.Entries[1].Agent != cfg.Agent {
		t.Fatal(page, err)
	}
	for _, file := range []string{"context.sqlite", "follow.sqlite"} {
		b, err := os.ReadFile(filepath.Join(cfg.Space, file))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("PRIVATE")) || bytes.Contains(b, []byte("private-session")) {
			t.Fatal("stored private input in", file)
		}
	}
}

func TestLargeEntries(t *testing.T) {
	cfg, s := project(t)
	cfg.Checkpoints = true
	fire(t, cfg, "one", "")
	for i := range 3 {
		appendTo(t, s, cfg.Thread, int64(i), strings.Repeat(fmt.Sprint(i), 4096))
	}
	for i := range 3 {
		got := fire(t, cfg, "one", "")
		if !strings.Contains(got, strings.Repeat(fmt.Sprint(i), 4096)) || strings.Contains(got, "Whisper[") != (i == 2) {
			t.Fatalf("bad page %d: %.100s", i, got)
		}
	}
	if got := fire(t, cfg, "two", ""); !strings.Contains(got, "Earlier revisions omitted") || !strings.Contains(got, strings.Repeat("2", 4096)) {
		t.Fatal("wrong recent window")
	}
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestFailedDelivery(t *testing.T) {
	cfg, s := project(t)
	fire(t, cfg, "one", "")
	appendTo(t, s, cfg.Thread, 0, "retry me")
	err := Run(t.Context(), cfg, strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"one"}`), brokenPipe{})
	if err == nil {
		t.Fatal("expected a failed write")
	}
	if got := fire(t, cfg, "one", ""); !strings.Contains(got, "retry me") {
		t.Fatal(got)
	}
}

func TestConcurrentStop(t *testing.T) {
	cfg, s := project(t)
	cfg.Checkpoints = true
	prefix := marker(t, fire(t, cfg, "one", ""))
	payload, _ := json.Marshal(event{Name: "Stop", Session: "one", Reply: prefix + "Only once"})
	ctx := t.Context()
	type result struct {
		err error
		out string
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			var buf bytes.Buffer
			err := Run(ctx, cfg, bytes.NewReader(payload), &buf)
			results <- result{err, buf.String()}
		}()
	}
	shared := 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
		}
		if strings.Contains(r.out, "Whisper shared") {
			shared++
		}
	}
	page, err := s.Resume(ctx, whisper.Resume{Thread: cfg.Thread})
	if err != nil || page.Head != 1 || shared != 1 {
		t.Fatal(page, err, shared)
	}
}

func TestManagedDiagnostics(t *testing.T) {
	cfg, s := project(t)
	inspect := func() Observation {
		t.Helper()
		o, err := Inspect(cfg.Space, cfg.Agent, cfg.Thread)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := inspect(); o != (Observation{}) {
		t.Fatal(o)
	}
	if _, err := os.Stat(filepath.Join(cfg.Space, "follow.sqlite")); !os.IsNotExist(err) {
		t.Fatal("inspection created a database")
	}
	appendTo(t, s, cfg.Thread, 0, "first entry")
	fire(t, cfg, "legacy", "")
	if o := inspect(); o.Checked != "" || !o.HighestCursor.Valid || o.HighestCursor.Int64 != 1 {
		t.Fatal(o)
	}
	code, err := ArmProbe(cfg.Space, cfg.Agent, cfg.Thread)
	if err != nil {
		t.Fatal(err)
	}
	manual := cfg
	cfg.Managed = true
	otherAgent, otherThread := cfg, cfg
	otherAgent.Agent, otherThread.Thread = "codex", "another"
	for _, c := range []Config{manual, otherAgent, otherThread} {
		if strings.Contains(fire(t, c, "another-session", ""), code) {
			t.Fatal("probe crossed binding")
		}
	}
	if o := inspect(); o.Probe != "pending" || o.Checked != "" {
		t.Fatal(o)
	}
	if got := fire(t, cfg, "legacy", ""); !strings.Contains(got, code) || strings.Contains(got, "first entry") {
		t.Fatal(got)
	}
	if o := inspect(); o.Checked == "" || o.Probe != "emitted" || o.Seen != 1 || o.Emitted != "" {
		t.Fatal(o)
	}
	if got := fire(t, cfg, "legacy", ""); got != "" {
		t.Fatal(got)
	}
	appendTo(t, s, cfg.Thread, 1, "second entry")
	if got := fire(t, cfg, "legacy", ""); !strings.Contains(got, "second entry") {
		t.Fatal(got)
	}
	fire(t, cfg, "legacy", "")
	if o := inspect(); o.Emitted == "" || o.First != 2 || o.Last != 2 || o.Seen != 2 {
		t.Fatal(o)
	}
	if page, err := s.Resume(t.Context(), whisper.Resume{Thread: cfg.Thread}); err != nil || page.Head != 2 {
		t.Fatal(page, err)
	}
}

func TestProbeExpiryAndBrokenOutput(t *testing.T) {
	cfg, s := project(t)
	cfg.Managed = true
	arm := func() {
		t.Helper()
		if _, err := ArmProbe(cfg.Space, cfg.Agent, cfg.Thread); err != nil {
			t.Fatal(err)
		}
	}
	arm()
	db, err := localdb.Open(cfg.Space, "follow.sqlite", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE observations SET expires=0"); err != nil {
		t.Fatal(err)
	}
	if got := fire(t, cfg, "s", ""); got != "" {
		t.Fatal(got)
	}
	if o, err := Inspect(cfg.Space, cfg.Agent, cfg.Thread); err != nil || o.Probe != "expired" {
		t.Fatal(o, err)
	}
	arm()
	appendTo(t, s, cfg.Thread, 0, "try again")
	err = Run(t.Context(), cfg, strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"s"}`), brokenPipe{})
	if err == nil {
		t.Fatal("expected broken pipe")
	}
	if o, err := Inspect(cfg.Space, cfg.Agent, cfg.Thread); err != nil || o.Probe != "output unconfirmed" || o.Seen != 0 || o.Emitted != "" {
		t.Fatal(o, err)
	}
	if got := fire(t, cfg, "s", ""); !strings.Contains(got, "try again") {
		t.Fatal(got)
	}
}

func TestFollowNeverAcknowledges(t *testing.T) {
	cfg, s := project(t)
	ctx := t.Context()
	if _, err := s.Publish(ctx, whisper.Publish{Thread: cfg.Thread, Kind: "handoff", To: cfg.Agent, Text: "Check the export"}); err != nil {
		t.Fatal(err)
	}
	cfg.Checkpoints = true
	prompt := fire(t, cfg, "session", "")
	if !strings.Contains(prompt, "handoff to claude") {
		t.Fatal(prompt)
	}
	fire(t, cfg, "session", marker(t, prompt)+"accepted")
	page, err := s.Handoffs(ctx, whisper.HandoffQuery{Thread: cfg.Thread})
	if err != nil || len(page.Handoffs) != 1 || page.Handoffs[0].Status != "pending" {
		t.Fatal(page, err)
	}
	writer, err := whisper.Open(cfg.Space, cfg.Agent, false)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Publish(ctx, whisper.Publish{Thread: cfg.Thread, Base: 2, Kind: "ack", HandoffRev: 1, Status: "accepted", Text: "Checking"}); err != nil {
		t.Fatal(err)
	}
	cfg.Agent = "codex"
	if got := fire(t, cfg, "other", ""); !strings.Contains(got, "r3 claude (ack for handoff r1: accepted): Checking") {
		t.Fatal(got)
	}
}
