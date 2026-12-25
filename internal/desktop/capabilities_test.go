//go:build darwin || linux

package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hysp-tech/ghostplex/internal/localdb"
)

var research = toolPolicy{Mode: "research", Web: true}

const probeOK = `if [ "$2" = '--ignore-user-config' ]; then
  test ! -s "$TRACE/stdin" || exit 1
  printf '%s\n' '--web-search --json'
  exit 0
fi
`

func TestResearchPrivateTurn(t *testing.T) {
	s := chatFixture(t, probeOK+`/bin/cat <<'JSON'
{"type":"thread.started","thread_id":"private-session"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","phase":"commentary","text":"draft idea"}}
{"type":"item.started","item":{"type":"web_search","query":"sensitive query"}}
{"type":"item.completed","item":{"type":"web_search","query":"sensitive query","results":[{"url":"private results"}]}}
{"type":"item.completed","item":{"type":"agent_message","phase":"final_answer","text":"Forecast\n\u0060\u0060\u0060html\n<h1>Weather</h1>\n\u0060\u0060\u0060"}}
{"type":"turn.completed"}
JSON`)
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "Bellevue")
	r.Model = "example-model"
	r.Tools = research
	if _, err := s.chat(ctx, r); !errors.Is(err, toolsChanged) {
		t.Fatal("silent escalation", err)
	}
	save := request{Action: "saveTools", Client: "codex", Thread: "main", Tools: research}
	if _, err := s.handle(ctx, save); err != nil {
		t.Fatal(err)
	}
	if err := s.saveTools(ctx, save); !errors.Is(err, toolsChanged) {
		t.Fatal("stale edit", err)
	}
	for _, name := range []string{"claude", "cursor"} {
		other := chatRequest(t, s, name, "same conversation")
		other.Tools = research
		if _, err := s.chat(ctx, other); err == nil || !strings.Contains(err.Error(), "Codex CLI") {
			t.Fatal(name, err)
		}
	}
	r.Action = "chatPreview"
	preview, err := s.chat(ctx, r)
	if err != nil || !strings.Contains(preview, "live web search") || strings.Contains(preview, "No tools") {
		t.Fatal(preview, err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("TRACE"), "args")); !os.IsNotExist(err) {
		t.Fatal("unexpected CLI before Send")
	}
	r.Action = "chatSend"
	if _, err := s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	c := waitChat(t, s, "completed")
	if c.latest().Search != "completed" || c.latest().Answer != "Forecast\n```html\n<h1>Weather</h1>\n```" || trace(t, "stdin") != preview {
		t.Fatal(c.latest())
	}
	args := trace(t, "args")
	for _, want := range []string{"--web-search\nlive\n--json\n", "--model\nexample-model\n", "--ignore-user-config", "--no-read-memories", "--disable\nshell_tool", "--disable\nunified_exec", "--disable\napps", "--disable\nhooks", "--no-subagents", "--sandbox\nread-only"} {
		if !strings.Contains(args, want) || strings.Contains(args, "web_search=") {
			t.Fatal(args)
		}
	}
	if !strings.HasSuffix(args, "\n-\n") {
		t.Fatal(args)
	}
	page, err := s.conversation(ctx, "main", c.latest().ID+1)
	if err != nil || page.latest().Search != "completed" {
		t.Fatal(page, err)
	}
	b, _ := json.Marshal(c)
	for _, hidden := range []string{"sensitive query", "draft idea", "private-session", "private results"} {
		if strings.Contains(string(b), hidden) {
			t.Fatal("event leaked", hidden)
		}
	}
	if strings.Contains(s.respond(`{"Action":"snapshot","Thread":"main"}`), "Forecast") {
		t.Fatal("research in shared context")
	}
	dispatch, _ := runtimeFor("codex", false)
	if !strings.Contains(strings.Join(dispatch.args, " "), `web_search="disabled"`) {
		t.Fatal("dispatch changed")
	}
}

func TestToolsDefaultsAndLegacy(t *testing.T) {
	s := chatFixture(t, probeOK+`printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"I searched"}}' '{"type":"turn.completed"}'`)
	ctx := t.Context()
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(chatSchema + `INSERT INTO turns(thread,harness,model,pin,question,state,started) VALUES('old','claude','','','legacy','completed','')`); err != nil {
		t.Fatal(err)
	}
	read := func(name string) toolPolicy {
		c, err := s.conversation(ctx, name, 0)
		if err != nil {
			t.Fatal(err)
		}
		return c.Tools
	}
	if read("old").Web {
		t.Fatal("old chat not off")
	}
	var tables int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='chat_tools'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("read migrated schema", err)
	}
	for _, bad := range []toolPolicy{{Web: true}, {Mode: "research"}, {Mode: "shell"}} {
		if err := s.saveTools(ctx, request{Client: "codex", Thread: "main", Tools: bad}); err == nil {
			t.Fatal("invalid policy", bad)
		}
	}
	save := request{Client: "codex", Thread: "another", Tools: research, SetDefault: true}
	if err := s.saveTools(ctx, save); err != nil {
		t.Fatal(err)
	}
	if read("old").Web || read("main") != research {
		t.Fatal("default not limited to new conversations")
	}
	r := chatRequest(t, s, "codex", "try")
	if _, err := s.chat(ctx, r); !errors.Is(err, toolsChanged) {
		t.Fatal("stale Chat request", err)
	}
	r.Tools = research
	if _, err := s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got := waitChat(t, s, "completed").latest().Search; got != "unreported" {
		t.Fatal("trusted model claim", got)
	}
	save.PreviousTools, save.DefaultTools, save.Tools = research, research, toolPolicy{Mode: "custom"}
	if err := s.saveTools(ctx, save); err != nil {
		t.Fatal(err)
	}
	if read("main") != research || read("new") != save.Tools || read("old").Web {
		t.Fatal("default changed a pinned chat")
	}
}

func TestResearchFailures(t *testing.T) {
	for _, tc := range []struct{ activity, script, configured string }{
		{"unavailable", `exit 2`, "none"},
		{"failed", probeOK + `echo '{"type":"item.completed","item":{"type":"web_search","status":"failed","query":"secret"}}'; exit 1`, "live web only"},
		{"attempted", probeOK + `echo '{"type":"item.started","item":{"type":"web_search"}}'; echo '{"type":"turn.failed"}'`, "live web only"},
	} {
		t.Run(tc.activity, func(t *testing.T) {
			s := chatFixture(t, tc.script)
			s.setChatDebug(true)
			ctx := t.Context()
			r := chatRequest(t, s, "codex", "secret")
			r.Tools = toolPolicy{Mode: "custom", Web: true}
			if err := s.saveTools(ctx, r); err != nil {
				t.Fatal(err)
			}
			if _, err := s.chat(ctx, r); err != nil {
				t.Fatal(err)
			}
			last := waitChat(t, s, "failed").latest()
			if last.Search != tc.activity || last.Answer != "" {
				t.Fatal(last)
			}
			if tc.activity == "unavailable" && (trace(t, "stdin") != "" || !strings.Contains(last.Failure, "wasn’t sent")) {
				t.Fatal("prompt sent despite failed probe")
			}
			report, err := s.debug.read("main", last.ID)
			if err != nil || !strings.Contains(report, "configured: "+tc.configured) || !strings.Contains(report, "search events: "+tc.activity) || strings.Contains(report, "secret") {
				t.Fatal(report, err)
			}
		})
	}
}

func TestResearchEventBoundaries(t *testing.T) {
	const done = `{"type":"turn.completed"}` + "\n"
	message := func(text string) string {
		b, _ := json.Marshal(text)
		return `{"type":"item.completed","item":{"type":"agent_message","text":` + string(b) + "}}\n"
	}
	const search = `{"type":"item.completed","item":{"type":"web_search"}}` + "\n"
	const fail = `{"type":"item.failed","item":{"type":"web_search"}}` + "\n"
	var w webSearch
	if answer, err := w.decode([]byte(message(search) + done)); err != nil || answer != search || w.activity != "unreported" {
		t.Fatal("assistant text treated as a tool event", err)
	}
	if answer, err := w.decode([]byte(fail + search + message("partial") + done)); err != nil || answer != "partial" || w.activity != "mixed" {
		t.Fatal("partial tool failure hidden", err)
	}
	for _, bad := range []string{message("incomplete"), message("ignore") + "not JSON\n" + done, message(strings.Repeat("x", (128<<10)+1)) + done, `{"type":"item.completed","item":{"type":"agent_message","phase":"commentary","text":"working"}}` + "\n" + done} {
		if answer, err := w.decode([]byte(bad)); err == nil || answer != "" {
			t.Fatal("invalid or intermediate result used as an answer")
		}
	}
}

func TestResearchLiveActivity(t *testing.T) {
	s := chatFixture(t, probeOK+`printf '%s\n' '{"type":"item.started","item":{"type":"web_search","query":"private term"}}'
while [ ! -f "$TRACE/finish" ]; do /bin/sleep .05; done
printf '%s\n' '{"type":"item.completed","item":{"type":"web_search"}}' '{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}' '{"type":"turn.completed"}'`)
	ctx := t.Context()
	r := chatRequest(t, s, "codex", "hello")
	r.Tools = research
	if err := s.saveTools(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.chat(ctx, r); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := s.conversation(ctx, "main", 0)
		if err != nil {
			t.Fatal(err)
		}
		last := c.latest()
		if len(last.Activity) >= 3 {
			if last.State != "running" || last.Activity[2].Kind != "search-started" {
				t.Fatal(last)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no live activity", last)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("TRACE"), "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	last := waitChat(t, s, "completed").latest()
	page, err := s.conversation(ctx, "main", last.ID+1)
	if err != nil {
		t.Fatal(err)
	}
	events := page.latest().Activity
	if len(events) != 5 || events[3].Kind != "search-completed" || events[4].Kind != "reply-completed" {
		t.Fatal(events)
	}
	if strings.Contains(page.prompt("", "", nil, 0), "search-started") || strings.Contains(s.respond(`{"Action":"snapshot","Thread":"main"}`), "search-started") {
		t.Fatal("activity leaked")
	}
}

func TestToolsUpgradeFrom027(t *testing.T) {
	s := chatFixture(t, "exit 1")
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(chatSchema + `CREATE TABLE chat_tools (thread TEXT PRIMARY KEY,mode TEXT NOT NULL,web INTEGER NOT NULL);
 CREATE TABLE chat_search(turn_id INTEGER PRIMARY KEY, activity TEXT NOT NULL);
 INSERT INTO chat_tools VALUES('main','research',1);
 INSERT INTO turns(thread,harness,model,pin,question,state,started) VALUES('main','codex','','','old','completed','');
 INSERT INTO chat_search VALUES(1,'completed')`); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	c, err := s.conversation(ctx, "main", 0)
	if err != nil || c.Tools != research || c.latest().Search != "completed" {
		t.Fatal(c, err)
	}
	if ok, err := hasPython(ctx, db); ok || err != nil {
		t.Fatal("read changed schema", err)
	}
	if err := s.saveTools(ctx, request{Thread: "main", Client: "codex", PreviousTools: research}); err != nil {
		t.Fatal(err)
	}
	if ok, err := hasPython(ctx, db); !ok || err != nil {
		t.Fatal("migration failed", err)
	}
	for i := range 35 {
		recordActivity(db, 1, toolEvent{Kind: "python-completed", MS: int64(i)})
	}
	c, err = s.conversation(ctx, "main", 0)
	if err != nil || c.Tools != (toolPolicy{}) || c.latest().Search != "completed" || len(c.latest().Activity) != 32 || c.latest().Activity[0].MS != 3 {
		t.Fatal(c, err)
	}
}

func TestPythonFence(t *testing.T) {
	if !pythonBlock("test\r\n```Python3\r\nprint(1)\r\n```", "print(1)") || !pythonBlock("~~~py\nprint(1)\n~~~", "print(1)") {
		t.Fatal("valid fence refused")
	}
	for _, bad := range []string{"\u202eprint(1)", "print(1)\n```\nother\n```python\nprint(2)", strings.Repeat("a", 32769)} {
		if pythonBlock("```python\n"+bad+"\n```", bad) {
			t.Fatal("invalid source accepted")
		}
	}
	if pythonBlock("```js\nprint(1)\n```", "print(1)") || pythonBlock("```python\nprint(1)", "print(1)") {
		t.Fatal("non-python or incomplete fence accepted")
	}
}
