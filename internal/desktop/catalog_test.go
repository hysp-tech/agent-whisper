//go:build darwin || linux

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestModelChoices(t *testing.T) {
	codex := parseModels("codex", []byte(`{"models":[
		{"slug":"secret","visibility":"hide"}, {"slug":"--unsafe"},
		{"slug":"org:one","visibility":"list","display_name":"One","support_verbosity":false,"base_instructions":"secret",
		 "supported_reasoning_levels":[{"effort":"max"},{"effort":"high"},{"effort":"invalid"}]},
		{"slug":"org:one"},{"slug":"two"}]}`))
	if len(codex) != 2 || codex[0].ID != "org:one" || codex[0].Label != "One" || codex[0].Verbosity == nil || *codex[0].Verbosity ||
		!slices.Equal(codex[0].Efforts, []string{"high", "max"}) || codex[1].Efforts != nil || codex[1].Verbosity != nil {
		t.Fatal(codex)
	}
	claude := parseModels("claude", []byte(`{"type":"control_response","response":{"request_id":"other","subtype":"success","response":{"models":[{"value":"secret"}]}}}
{"type":"control_response","response":{"request_id":"catalog","subtype":"success","response":{"account":{"email":"secret"},"models":[{"value":"default"},{"value":"opus[1m]","displayName":"Opus","supportsEffort":true,"supportedEffortLevels":["high"]},{"value":"haiku"},{"value":"bad[x]"}]}}}`))
	if len(claude) != 2 || claude[0].ID != "opus[1m]" || claude[1].Efforts == nil || len(claude[1].Efforts) != 0 {
		t.Fatal(claude)
	}
	if opts, err := (harnessProfile{Model: claude[0].ID}).options("claude"); err != nil || !slices.Equal(opts, []string{"--model", "opus[1m]"}) || validModelID("codex", claude[0].ID) {
		t.Fatal(opts, err)
	}
	cursor := parseModels("cursor", []byte("Available models\n\x1b[32mauto\x1b[0m - Auto (default)\r\norg-1-high-fast - High Fast\u200b\ncomposer - Composer\nauto - duplicate\nTip: use --model ...\n--force - secret\n"))
	if len(cursor) != 3 || cursor[0].Efforts == nil || cursor[1].Label != "High Fast" || cursor[1].Efforts == nil || cursor[2].Efforts != nil {
		t.Fatal(cursor)
	}
	for _, list := range [][]modelChoice{codex, claude, cursor} {
		b, _ := json.Marshal(list)
		if strings.Contains(string(b), "secret") {
			t.Fatal(string(b))
		}
	}
}

func TestCatalogListingOnly(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *codex) printf '%s' '{"models":[{"slug":"one"}]}' ;;
 *claude) printf '%s' '{"type":"control_response","response":{"request_id":"catalog","subtype":"success","response":{"models":[{"value":"one"}]}}}' ;;
 *cursor-agent) printf '%s' 'one - One' ;;
esac`)
	ctx := t.Context()
	for _, client := range []string{"codex", "claude", "cursor"} {
		r := chatRequest(t, s, client, "private question")
		r.Action = "startCatalog"
		path := r.Token
		r.Token = filepath.Join(s.project.Root, "changed")
		if _, err := s.handle(ctx, r); err == nil {
			t.Fatal("accepted changed path")
		}
		r.Token = path
		id, err := s.handle(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			result, err = s.handle(ctx, request{Action: "readCatalog", Token: id.(string)})
			if err != nil || result != nil {
				break
			}
		}
		list, ok := result.([]modelChoice)
		if err != nil || !ok || len(list) != 1 || list[0].ID != "one" {
			t.Fatal(client, result, err)
		}
		args := trace(t, "args")
		wantInput := ""
		switch client {
		case "codex":
			if args != "debug\nmodels\n--bundled\n" {
				t.Fatal(args)
			}
		case "claude":
			wantInput = claudeInitialize
			if !strings.Contains(args, "--tools\n\n") || !strings.Contains(args, "--no-session-persistence") {
				t.Fatal(args)
			}
		case "cursor":
			if !strings.Contains(args, "--list-models\n") || strings.Contains(args, "--print") {
				t.Fatal(args)
			}
		}
		if trace(t, "stdin") != wantInput || strings.Contains(args, *r.Text) || strings.Contains(trace(t, "cwd"), s.project.Root) {
			t.Fatal("unexpected prompt or cwd")
		}
	}
	if _, err := os.Stat(filepath.Join(s.project.Space, chatFile)); !os.IsNotExist(err) {
		t.Fatal("lookup wrote private data")
	}
}

func TestCatalogCancelAndFailure(t *testing.T) {
	s := chatFixture(t, `case "$0" in
 *codex) exec /bin/sleep 30 ;;
 *) echo 'sensitive error' >&2; exit 1 ;;
esac`)
	ctx := t.Context()
	start := func(name string) string {
		r := chatRequest(t, s, name, "")
		r.Action = "startCatalog"
		id, err := s.handle(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return id.(string)
	}
	id := start("codex")
	j := s.catalog
	if _, err := s.handle(ctx, request{Action: "cancelCatalog", Token: id}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-j.done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not stop catalog")
	}
	newID := start("claude")
	if _, err := s.handle(ctx, request{Action: "cancelCatalog", Token: id}); err == nil || s.catalog == nil {
		t.Fatal("stale cancel")
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, err := s.handle(ctx, request{Action: "readCatalog", Token: newID})
		if err != nil {
			if strings.Contains(err.Error(), "sensitive") || !strings.Contains(err.Error(), "manually") {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no failure returned")
}
