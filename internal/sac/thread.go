package sac

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// Thread metadata belongs to the dashboard. Existing protocol threads need
// no rows, and a named empty thread must not manufacture a shared revision.
const createThreads = `CREATE TABLE IF NOT EXISTS desktop_threads (
	name TEXT PRIMARY KEY, description TEXT NOT NULL, pinned INTEGER NOT NULL,
	archived INTEGER NOT NULL, version INTEGER NOT NULL, display_name TEXT NOT NULL DEFAULT '')`

// Inspect in the same transaction as the read/write. Existing dashboards can
// continue to use the five original columns after a local rename.
const threadSchema = `SELECT count(*)>0, count(*) FILTER (WHERE name='display_name')>0
	FROM pragma_table_info('desktop_threads')`

type ThreadSettings struct {
	DisplayName      string // local label only; never a routing key
	Description      string
	Pinned, Archived bool
	Version          int64 // optimistic lock, independent of shared revisions
}

// SaveThread optionally saves an editable first message with the new thread.
// The caller must still use Resolve for publication, even for copied posts.
func (s *Store) SaveThread(ctx context.Context, name string, settings ThreadSettings, create bool, first *string) (int64, error) {
	if s.readOnly || s.agent != "user" {
		return 0, errors.New("thread settings require the local reviewer")
	}
	if !ValidLabel(name) || settings.Version < 0 || (create && (name == "main" || settings.Version != 0)) || (!create && first != nil) {
		return 0, errors.New("choose a valid new thread name or edit an existing thread")
	}
	if settings.Archived && (name == "main" || settings.Pinned || create) {
		return 0, errors.New("only existing, unpinned threads other than main can be archived")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = writeThreadSettings(ctx, tx, name, settings, create); err != nil {
		return 0, err
	}
	var id int64
	if first != nil {
		p := Publish{Thread: name, Kind: "message", Text: *first}
		if err := p.Validate(); err != nil {
			return 0, err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO drafts(thread,base,agent,kind,body,recipient,handoff_rev,status)
			VALUES(?,?,?,?,?,?,?,?) RETURNING id`, p.args(s.agent)...).Scan(&id)
		if err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func ensureThreadSettings(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, createThreads); err != nil {
		return err
	}
	var exists, labels bool
	if err := tx.QueryRowContext(ctx, threadSchema).Scan(&exists, &labels); err != nil {
		return err
	}
	if !labels {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE desktop_threads ADD COLUMN display_name TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}

// InsertChatThread reserves a previously unused local thread within a desktop
// transfer transaction. Only local metadata is created, never a shared revision.
func InsertChatThread(ctx context.Context, tx *sql.Tx, name string, t ThreadSettings) error {
	if !ValidLabel(name) || name == "main" {
		return errors.New("invalid thread name")
	}
	return writeThreadSettings(ctx, tx, name, ThreadSettings{DisplayName: t.DisplayName, Description: t.Description}, true)
}

func writeThreadSettings(ctx context.Context, tx *sql.Tx, name string, settings ThreadSettings, create bool) error {
	label := strings.TrimSpace(settings.DisplayName)
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > 80 || strings.ContainsAny(label, "\x00\r\n") {
		return errors.New("use a single-line display name of up to 80 characters")
	}
	desc := strings.TrimSpace(settings.Description)
	if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > 240 || strings.ContainsRune(desc, 0) {
		return errors.New("use a description of up to 240 characters without NUL")
	}
	if err := ensureThreadSettings(ctx, tx); err != nil {
		return err
	}
	var err error
	var version int64
	if settings.Version == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO desktop_threads(name,description,pinned,archived,version,display_name)
		SELECT ?1,?2,?3,?4,1,?5 WHERE NOT ?6 OR (
			NOT EXISTS(SELECT 1 FROM entries WHERE thread=?1) AND NOT EXISTS(SELECT 1 FROM drafts WHERE thread=?1))
		ON CONFLICT(name) DO NOTHING RETURNING version`, name, desc, settings.Pinned, settings.Archived, label, create).Scan(&version)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE desktop_threads SET description=?,pinned=?,archived=?,display_name=?,version=version+1
			WHERE name=? AND version=? RETURNING version`, desc, settings.Pinned, settings.Archived, label, name, settings.Version).Scan(&version)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if create {
			return errors.New("thread already exists; choose another name")
		}
		return errors.New("thread settings changed; reopen and try again")
	}
	return err
}
