package desktop

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

// Initialize empty destinations and upgrade older private databases before
// attaching them. Never create an empty file in place of a missing source.
func prepareChat(ctx context.Context, space string) error {
	db, err := localdb.Open(space, chatFile, false)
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
	return tx.Commit()
}

func attachChatDB(ctx context.Context, c *sql.Conn, name, space, file string) error {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(space, file)), RawQuery: "mode=rw"}
	_, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS "+name, u.String())
	if err != nil {
		return err
	}
	// SQLite's cross-file crash atomicity requires rollback journals.
	var mode string
	if err = c.QueryRowContext(ctx, "PRAGMA "+name+".journal_mode").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" && mode != "truncate" && mode != "persist" {
		return errors.New("transfer requires SQLite rollback journals")
	}
	return nil
}

// Private transcripts only. No published history, tool grants, pending MCP
// proposals, credentials or agent routing are exported to the destination.
func (s *session) transferChat(ctx context.Context, r request) error {
	move := r.Mode == "move"
	if !sac.ValidLabel(r.Thread) || !sac.ValidLabel(r.NewThread) || r.NewThread == "main" || (!move && r.Mode != "copy") || (move && r.Destination == s.spaceID()) {
		return errors.New("choose a new thread ID and a valid workspace")
	}
	target, err := s.workspaceTarget(ctx, r.Destination)
	if err != nil {
		return err
	}
	if _, err = os.Stat(filepath.Join(s.project.Space, chatFile)); errors.Is(err, os.ErrNotExist) {
		return errors.New("this thread has no private messages")
	} else if err != nil {
		return err
	}
	dst := session{project: target}
	for _, lock := range []struct {
		s    *session
		name string
	}{{s, r.Thread}, {&dst, r.NewThread}} {
		f, err := lock.s.chatLock(lock.name)
		if err != nil {
			return errors.New("a chat is busy; finish the run or choose a different thread")
		}
		defer f.Close()
	}
	if err = prepareChat(ctx, s.project.Space); err != nil {
		return err
	}
	same := s.project.Space == target.Space
	if !same {
		if err = prepareChat(ctx, target.Space); err != nil {
			return err
		}
	}
	db, err := localdb.Open(target.Space, "context.sqlite", false)
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err = attachChatDB(ctx, conn, "dest", target.Space, chatFile); err != nil {
		return err
	}
	src := "dest"
	if !same {
		src = "src"
		if err = attachChatDB(ctx, conn, src, s.project.Space, chatFile); err != nil {
			return err
		}
		if move {
			if err = attachChatDB(ctx, conn, "origin", s.project.Space, "context.sqlite"); err != nil {
				return err
			}
		}
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mode string
	if err = tx.QueryRowContext(ctx, "PRAGMA main.journal_mode").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" && mode != "truncate" && mode != "persist" {
		return errors.New("transfer requires SQLite rollback journals")
	}
	if err = sac.InsertChatThread(ctx, tx, r.NewThread, r.Settings); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dest.turns WHERE thread=?1 UNION ALL SELECT 1 FROM dest.chat_tools WHERE thread=?1 UNION ALL SELECT 1 FROM dest.resource_selection WHERE thread=?1)`, r.NewThread).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errors.New("destination already has a chat with this ID")
	}
	// Names below are fixed schema names, never user-controlled identifiers.
	exec := func(q string, args ...any) error {
		_, err := tx.ExecContext(ctx, strings.ReplaceAll(q, "src.", src+"."), args...)
		return err
	}
	if err = exec(`CREATE TEMP TABLE mapping AS SELECT id AS old, row_number() OVER(ORDER BY id)+(SELECT max(coalesce(max(id),0), (SELECT floor FROM dest.chat_ids)) FROM dest.turns) AS fresh FROM src.turns WHERE thread=?`, r.Thread); err != nil {
		return err
	}
	var latest int64
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(old),0) FROM mapping").Scan(&latest); err != nil {
		return err
	}
	if latest == 0 {
		return errors.New("this thread has no private messages to transfer")
	}
	if latest != r.Base {
		return errors.New("this chat changed; check the latest messages and try again")
	}
	if err = exec(`INSERT INTO dest.turns(id,thread,harness,model,pin,question,answer,state,started) SELECT m.fresh,?,t.harness,t.model,t.pin,t.question,t.answer,CASE WHEN t.state='running' THEN 'interrupted' ELSE t.state END,t.started FROM src.turns t JOIN mapping m ON m.old=t.id`, r.NewThread); err != nil {
		return err
	}
	if err = exec(`INSERT INTO dest.chat_panels(thread,turn_id,block,width,opened) SELECT ?,fresh,block,width,opened FROM src.chat_panels JOIN mapping ON turn_id=old WHERE thread=?`, r.NewThread, r.Thread); err != nil {
		return err
	}
	if err = exec(`INSERT INTO dest.chat_tools(thread,mode,web,python,mcp) VALUES(?,'',0,0,'')`, r.NewThread); err != nil {
		return err
	}
	if err = exec(`INSERT INTO dest.chat_revisions(turn_id,parent,block,language) SELECT m.fresh,p.fresh,r.block,r.language FROM src.chat_revisions r JOIN mapping m ON r.turn_id=m.old JOIN mapping p ON r.parent=p.old;
 INSERT INTO dest.chat_activity(turn_id,kind,ms,block) SELECT fresh,kind,ms,block FROM src.chat_activity JOIN mapping ON turn_id=old ORDER BY id;
 INSERT INTO dest.chat_search(turn_id,activity) SELECT fresh,activity FROM src.chat_search JOIN mapping ON turn_id=old;`); err != nil {
		return err
	}
	if move {
		if err = exec(`UPDATE src.chat_ids SET floor=max(floor,(SELECT max(old) FROM mapping));
 DELETE FROM src.resource_calls WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.resource_selection WHERE thread=(SELECT thread FROM src.turns WHERE id=(SELECT max(old) FROM mapping));
 DELETE FROM src.chat_mcp WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.chat_activity WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.chat_search WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.chat_revisions WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.chat_panels WHERE turn_id IN (SELECT old FROM mapping);
 DELETE FROM src.turns WHERE id IN (SELECT old FROM mapping);`); err != nil {
			return err
		}
		if err = exec(`DELETE FROM src.chat_tools WHERE thread=?`, r.Thread); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM origin.sqlite_master WHERE name='desktop_threads')`).Scan(&exists); err != nil {
			return err
		}
		if exists && r.Thread != "main" {
			if err = exec(`DELETE FROM origin.desktop_threads WHERE name=?1 AND version=?2 AND NOT EXISTS(SELECT 1 FROM origin.entries WHERE thread=?1 UNION ALL SELECT 1 FROM origin.drafts WHERE thread=?1)`, r.Thread, r.Settings.Version); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
