package desktop

import (
	"context"
	"database/sql"
	"errors"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// The zero value is Chat, including for clients and conversations predating Tools.
// A preset is not a grant of any future capabilities.
type toolPolicy struct {
	Mode   string
	Web    bool
	Python bool
	MCP    string `json:",omitempty"` // newline-separated test ticket:tool pairs
}

func (p toolPolicy) valid() bool {
	return p == (toolPolicy{}) || p == (toolPolicy{Mode: "research", Web: true}) || (p.Mode == "custom" && len(p.MCP) <= 4096)
}

func (p toolPolicy) check(client string) error {
	if _, ok := chatHarnesses[client]; !ok {
		return errors.New("choose a chat harness")
	}
	if !p.valid() {
		return errors.New("choose Chat, Research or Custom in Tools")
	}
	if p.Web && !chatHarnesses[client].Web {
		return errors.New("live search requires Codex CLI; switch to Codex or choose Chat in Tools")
	}
	if p.Python && pythonPath() == "" {
		return errors.New("local Python requires macOS with Xcode or Command Line Tools; turn off Python in Tools to continue")
	}
	return nil
}

var toolsChanged = errors.New("tools changed in another window; review Tools before sending")

const toolSchema = `CREATE TABLE IF NOT EXISTS chat_tools (
 thread TEXT PRIMARY KEY, mode TEXT NOT NULL, web INTEGER NOT NULL, python INTEGER NOT NULL DEFAULT 0, mcp TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS chat_mcp (
 turn_id INTEGER PRIMARY KEY, selection TEXT NOT NULL, used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS chat_activity (
 id INTEGER PRIMARY KEY, turn_id INTEGER NOT NULL, kind TEXT NOT NULL, ms INTEGER NOT NULL, block INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS activity_by_turn ON chat_activity(turn_id,id);
CREATE TABLE IF NOT EXISTS chat_search (
 turn_id INTEGER PRIMARY KEY, activity TEXT NOT NULL
);`

type policyReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func hasPython(ctx context.Context, db policyReader) (bool, error) {
	return hasToolColumn(ctx, db, "python")
}
func hasToolColumn(ctx context.Context, db policyReader, column string) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('chat_tools') WHERE name=?)`, column).Scan(&ok)
	return ok, err
}

// A v0.27 database remains read-only until the next Send or Apply.
func ensureTools(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, chatSchema+toolSchema+resourceChatSchema); err != nil {
		return err
	}
	ok, err := hasPython(ctx, tx)
	if err == nil && !ok {
		_, err = tx.ExecContext(ctx, `ALTER TABLE chat_tools ADD COLUMN python INTEGER NOT NULL DEFAULT 0`)
	}
	if err != nil {
		return err
	}
	ok, err = hasToolColumn(ctx, tx, "mcp")
	if err == nil && !ok {
		_, err = tx.ExecContext(ctx, `ALTER TABLE chat_tools ADD COLUMN mcp TEXT NOT NULL DEFAULT ''`)
	}
	return err
}

// The empty key is the project default. Only a conversation with no turns
// and no explicit setting inherits it. Never upgrade an existing chat to web.
func policies(ctx context.Context, db policyReader, thread string) (toolPolicy, toolPolicy, error) {
	var p, def toolPolicy
	var inherit bool
	ok, err := hasPython(ctx, db)
	if err != nil {
		return p, def, err
	}
	python := "0,0,"
	if ok {
		python = "coalesce(t.python,0),coalesce(d.python,0),"
	}
	ok, err = hasToolColumn(ctx, db, "mcp")
	if err != nil {
		return p, def, err
	}
	mcp := "'','',"
	if ok {
		mcp = "coalesce(t.mcp,''),coalesce(d.mcp,''),"
	}
	err = db.QueryRowContext(ctx, `SELECT `+mcp+python+` coalesce(t.mode,''),coalesce(t.web,0),coalesce(d.mode,''),coalesce(d.web,0),
	 t.thread IS NULL AND NOT EXISTS (SELECT 1 FROM turns WHERE thread=?)
	 FROM (SELECT 1) LEFT JOIN chat_tools t ON t.thread=? LEFT JOIN chat_tools d ON d.thread=''`, thread, thread).Scan(&p.MCP, &def.MCP, &p.Python, &def.Python, &p.Mode, &p.Web, &def.Mode, &def.Web, &inherit)
	if err == nil && (!p.valid() || !def.valid()) {
		err = errors.New("invalid private chat tool settings")
	}
	if inherit {
		p = def
	}
	return p, def, err
}

func (s *session) saveTools(ctx context.Context, r request) error {
	if !sac.ValidLabel(r.Thread) || r.ReadProject {
		return errors.New("choose a private conversation")
	}
	if err := r.Tools.check(r.Client); err != nil {
		return err
	}
	if _, err := s.resolveTools(ctx, r.Tools.MCP); err != nil {
		return err
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = ensureTools(ctx, tx); err != nil {
		return err
	}
	p, def, err := policies(ctx, tx, r.Thread)
	if err != nil {
		return err
	}
	if p != r.PreviousTools || (r.SetDefault && def != r.DefaultTools) {
		return toolsChanged
	}
	if p.MCP != "" && p.MCP != r.Tools.MCP {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_mcp SET used=1 WHERE turn_id=(SELECT max(id) FROM turns WHERE thread=?)`, r.Thread); err != nil {
			return err
		}
	}
	if err = writePolicy(ctx, tx, r.Thread, r.Tools); err != nil {
		return err
	}
	if r.SetDefault {
		defaults := r.Tools
		if r.MCPOnly {
			defaults = def.withMCP(r.Tools.MCP)
		}
		if err = writePolicy(ctx, tx, "", defaults); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func writePolicy(ctx context.Context, tx *sql.Tx, thread string, p toolPolicy) error {
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO chat_tools(thread,mode,web,python,mcp) VALUES(?,?,?,?,?)`, thread, p.Mode, p.Web, p.Python, p.MCP)
	return err
}

// Recheck inside the turn transaction. A different window may have changed
// either the default or this thread since the preview. Pin the first send.
func startTools(ctx context.Context, tx *sql.Tx, r request) error {
	p, _, err := policies(ctx, tx, r.Thread)
	if err != nil {
		return err
	}
	if p != r.Tools {
		return toolsChanged
	}
	if r.Base == 0 {
		return writePolicy(ctx, tx, r.Thread, p)
	}
	return nil
}

func (c *conversation) loadTools(ctx context.Context, db *sql.DB, thread string, before int64) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='chat_tools')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if before == 0 {
		var err error
		c.Tools, c.DefaultTools, err = policies(ctx, db, thread)
		if err != nil {
			return err
		}
	}
	if len(c.Turns) == 0 {
		return nil
	}
	// At this point turns are still newest-first. Old text cannot acquire
	// authority by enabling MCP after the reply arrived.
	if t := c.Turns[0]; before == 0 && c.Tools.MCP != "" && t.State == "completed" {
		if p := parseProposal(t.Answer, c.Tools.MCP); p != nil {
			var ok bool
			if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_mcp WHERE turn_id=? AND selection=? AND used=0)`, t.ID, c.Tools.MCP).Scan(&ok); err != nil {
				return err
			}
			if ok {
				c.PendingMCP = p.Tool
			}
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT t.id,s.activity FROM turns t JOIN chat_search s ON t.id=s.turn_id
	 WHERE t.thread=? AND t.id BETWEEN ? AND ?`, thread, c.Turns[len(c.Turns)-1].ID, c.Turns[0].ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := make(map[int64]*turn, len(c.Turns))
	for i := range c.Turns {
		byID[c.Turns[i].ID] = &c.Turns[i]
	}
	for rows.Next() {
		var id int64
		var activity string
		if err := rows.Scan(&id, &activity); err != nil {
			return err
		}
		if t := byID[id]; t != nil {
			t.Search = activity
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return loadActivity(ctx, db, thread, c.Turns, byID)
}

// Publish the answer and CLI-reported activity together, even after Stop.
func finishChat(db *sql.DB, id int64, state, answer string, search *webSearch) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if search != nil {
		if _, err = tx.Exec(`UPDATE chat_search SET activity=? WHERE turn_id=?`, search.activity, id); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE turns SET state=?,answer=? WHERE id=?`, state, answer, id); err != nil {
		return err
	}
	return tx.Commit()
}
