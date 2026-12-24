package desktop

import (
	"context"
	"database/sql"
	"errors"
	"regexp"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// References, never a second copy of the transcript. Block is the zero-based
// card in a completed answer. Only an explicit revision request creates an edge.
const workspaceSchema = `CREATE TABLE IF NOT EXISTS chat_revisions (
 turn_id INTEGER PRIMARY KEY, parent INTEGER NOT NULL, block INTEGER NOT NULL, language TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_parent ON chat_revisions(parent);
CREATE TABLE IF NOT EXISTS chat_panels (
 thread TEXT PRIMARY KEY, turn_id INTEGER NOT NULL, block INTEGER NOT NULL, width INTEGER NOT NULL, opened INTEGER NOT NULL
);`

type artifactRef struct {
	Turn  int64
	Block int
}

type artifactPanel struct {
	artifactRef
	Width int // percent of the space beside the sidebar
	Open  bool
}

type artifactRevision struct {
	artifactRef
	Language string
	Source   string `json:",omitempty"` // selected card, supplied only on preview/send
}

var artifactLanguage = regexp.MustCompile(`^[a-z0-9_+#.\-]{1,40}$`)

func (a artifactRef) validate(ctx context.Context, db *sql.DB, thread string) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM turns WHERE thread=? AND id=? AND state='completed')`, thread, a.Turn).Scan(&exists); err != nil {
		return err
	}
	if !exists || a.Block < 0 || a.Block >= 16 {
		return errors.New("select an artifact in this conversation")
	}
	return nil
}

func (s *session) savePanel(ctx context.Context, thread string, p *artifactPanel) error {
	if !sac.ValidLabel(thread) || p == nil || p.Width < 15 || p.Width > 85 {
		return errors.New("invalid workspace settings")
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := p.validate(ctx, db, thread); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, workspaceSchema); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO chat_panels(thread,turn_id,block,width,opened) VALUES(?,?,?,?,?)`, thread, p.Turn, p.Block, p.Width, p.Open)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Older databases stay read-only until a send or panel change.
func hasWorkspace(ctx context.Context, db *sql.DB) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='chat_revisions')`).Scan(&ok)
	return ok, err
}

func readTurns(rows *sql.Rows, limit int) ([]turn, bool, error) {
	defer rows.Close()
	var turns []turn
	for rows.Next() {
		if len(turns) == limit {
			return turns, true, nil
		}
		var t turn
		var a artifactRevision
		if err := rows.Scan(&t.ID, &t.Harness, &t.Model, &t.pin, &t.Question, &t.Answer, &t.State, &t.Started, &a.Turn, &a.Block, &a.Language); err != nil {
			return nil, false, err
		}
		if t.State == "failed" {
			t.Failure, t.Answer = t.Answer, ""
		}
		if a.Turn != 0 {
			t.Revision = &a
		}
		turns = append(turns, t)
	}
	return turns, false, rows.Err()
}

const turnFields = `SELECT t.id,t.harness,t.model,t.pin,t.question,t.answer,t.state,t.started,`
const withRevisions = turnFields + `coalesce(r.parent,0),coalesce(r.block,0),coalesce(r.language,'') FROM turns t LEFT JOIN chat_revisions r ON r.turn_id=t.id `

// Retrieve just the related answers for a paged-out selection. Don't add
// them to chat history or future prompts. A turn can contain several cards;
// the renderer resolves which card was revised, using the same Markdown lexer.
func (s *session) artifactFamily(ctx context.Context, thread string, id, before int64) ([]turn, error) {
	if !sac.ValidLabel(thread) || id < 1 || before < 1 {
		return nil, errors.New("invalid artifact selection")
	}
	db, err := localdb.Open(s.project.Space, chatFile, true)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := (artifactRef{Turn: id}).validate(ctx, db, thread); err != nil {
		return nil, err
	}
	ok, err := hasWorkspace(ctx, db)
	if err != nil || !ok {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `WITH RECURSIVE related(id) AS (
	 VALUES(?) UNION SELECT r.parent FROM chat_revisions r JOIN related ON related.id=r.turn_id
	 UNION SELECT r.turn_id FROM chat_revisions r JOIN related ON related.id=r.parent
	) `+withRevisions+`WHERE t.thread=? AND t.state='completed' AND t.id IN related AND t.id<? ORDER BY t.id DESC LIMIT ?`, id, thread, before, chatPageSize)
	if err != nil {
		return nil, err
	}
	turns, _, err := readTurns(rows, chatPageSize)
	return turns, err
}
