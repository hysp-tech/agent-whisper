//go:build darwin || linux

package desktop

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChatDebugOptIn(t *testing.T) {
	s := chatFixture(t, `echo 'error: unexpected status 404: model_not_found; Bearer sensitive-token' >&2
/bin/cat "$TRACE/stdin" >&2
echo 'private stdout'
exit 17`)
	ctx := t.Context()
	send := func() *conversation {
		r := chatRequest(t, s, "codex", "secret question")
		r.Pin, r.Model = "secret pin", "router:test-model"
		if _, err := s.handle(ctx, r); err != nil {
			t.Fatal(err)
		}
		return waitChat(t, s, "failed")
	}
	first := send()
	if first.latest().Failure != codexModelHint.Error() || first.latest().Answer != "" {
		t.Fatal("expected actionable, sanitized model hint without enabling debug")
	}
	if first.DebugTurns != nil {
		t.Fatal("debug on by default")
	}
	s.setChatDebug(true)
	if _, err := s.debug.read("main", first.latest().ID); err == nil {
		t.Fatal("retroactive report")
	}
	second := send()
	id := second.latest().ID
	if !slices.Equal(second.DebugTurns, []int64{id}) {
		t.Fatal(second.DebugTurns)
	}
	data, err := s.handle(ctx, request{Action: "chatDebug", Thread: "main", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	text := data.(string)
	for _, want := range []string{"Harness: codex", "Model: router:test-model", "Exit code: 17", "HTTP 404", "model unavailable", "runtime.go:", "conversation.go:"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in %s", want, text)
		}
	}
	for _, omit := range []string{"sensitive-token", "secret question", "secret pin", "private stdout", os.Getenv("TRACE"), s.project.Root, s.project.Space, "Bearer"} {
		if strings.Contains(text, omit) {
			t.Fatal("private text in report")
		}
	}
	if _, err := s.debug.read("another", id); err == nil {
		t.Fatal("cross-thread report")
	}
	for _, snapshot := range []string{s.respond(`{"Action":"snapshot","Thread":"main"}`), s.respond(`{"Action":"snapshot","Private":true,"Thread":"main"}`), second.prompt("", "next", nil, 0)} {
		if strings.Contains(snapshot, "sensitive-token") || strings.Contains(snapshot, "GhostPlex stack") || strings.Contains(snapshot, "HTTP 404") {
			t.Fatal("debug data escaped")
		}
	}
	old := s.debug
	s.setChatDebug(false)
	if _, err := s.debug.read("main", id); err == nil {
		t.Fatal("disabled report")
	}
	s.setChatDebug(true)
	old.add(chatReport{"main", 999, "late failure"})
	if ids := s.debug.turns("main"); ids == nil || len(ids) != 0 {
		t.Fatal("old reports after re-enable", ids)
	}
	other := &session{project: s.project}
	other.setChatDebug(true)
	if c, err := other.conversation(ctx, "main", 0); err != nil || len(c.DebugTurns) != 0 || c.latest().Answer != "" || c.latest().Failure != codexModelHint.Error() {
		t.Fatal("report persisted", err)
	}
}

func TestChatDebugStages(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *claude) echo 'private malformed reply' ;;
 *cursor-agent) echo '[resource_exhausted] private' >&2; exit 2 ;;
 *codex) printf '   ' ;;
esac`)
	s.setChatDebug(true)
	for _, tc := range []struct{ name, want string }{{"claude", "decode CLI result"}, {"cursor", "usage limit"}, {"codex", "empty reply"}} {
		r := chatRequest(t, s, tc.name, "hello")
		if _, err := s.chat(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		c := waitChat(t, s, "failed")
		report, err := s.debug.read("main", c.latest().ID)
		if err != nil || !strings.Contains(report, tc.want) || strings.Contains(report, "private malformed") {
			t.Fatal(tc.name, report, err)
		}
	}
}

func TestChatDebugLimits(t *testing.T) {
	s := chatFixture(t, `echo 'ok'`)
	s.setChatDebug(true)
	r := chatRequest(t, s, "codex", "hello")
	if _, err := s.chat(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if len(waitChat(t, s, "completed").DebugTurns) != 0 {
		t.Fatal("success created a report")
	}
	a, _ := s.chatAdapter("codex", harnessProfile{}, toolPolicy{})
	a.debug = &chatTrace{store: s.debug, id: 2, thread: "main", harness: "codex"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a.run(ctx, r.Token, "", "stop")
	if len(s.debug.turns("main")) != 0 {
		t.Fatal("stop created a report")
	}
	ctx, cancel = context.WithTimeout(t.Context(), -time.Second)
	defer cancel()
	a.run(ctx, r.Token, "", "timeout")
	if text, err := s.debug.read("main", 2); err != nil || !strings.Contains(text, "reply timeout") {
		t.Fatal(text, err)
	}
	for i := range maxChatReports {
		s.debug.add(chatReport{"main", int64(3 + i), "sample"})
	}
	if ids := s.debug.turns("main"); len(ids) != maxChatReports || ids[0] != 3 {
		t.Fatal(ids)
	}
}
