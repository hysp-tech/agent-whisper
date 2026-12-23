package whisper

import (
	"context"
	"database/sql"
	"errors"
)

// Version zero is the unversioned database used through 0.6.
const schemaV0 = `CREATE TABLE IF NOT EXISTS entries (
	id INTEGER PRIMARY KEY,
	thread TEXT NOT NULL,
	rev INTEGER NOT NULL,
	agent TEXT NOT NULL,
	kind TEXT NOT NULL,
	recipient TEXT NOT NULL,
	body TEXT NOT NULL,
	created TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	UNIQUE(thread, rev)
);
CREATE TABLE IF NOT EXISTS drafts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	agent TEXT NOT NULL, thread TEXT NOT NULL, base INTEGER NOT NULL,
	kind TEXT NOT NULL, recipient TEXT NOT NULL, body TEXT NOT NULL,
	created TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
)`

const upgradeV1 = `ALTER TABLE entries ADD COLUMN handoff_rev INTEGER NOT NULL DEFAULT 0;
ALTER TABLE entries ADD COLUMN status TEXT NOT NULL DEFAULT '';
ALTER TABLE drafts ADD COLUMN handoff_rev INTEGER NOT NULL DEFAULT 0;
ALTER TABLE drafts ADD COLUMN status TEXT NOT NULL DEFAULT '';
CREATE INDEX ack_history ON entries(thread, handoff_rev, rev) WHERE kind='ack';
CREATE INDEX directed ON entries(thread, rev) WHERE kind='handoff' AND recipient<>'';
CREATE INDEX contributions ON entries(thread, agent, rev);
PRAGMA user_version=1;`

// Several MCP processes can start together. Double-check under the writer
// lock and expose both tables' new columns atomically.
func initialize(db *sql.DB) (err error) {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version == 1 {
		return nil
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if _, err := conn.ExecContext(ctx, schemaV0+";"+upgradeV1); err != nil {
			return err
		}
	case 1:
	default:
		return errors.New("unsupported context database version")
	}
	_, err = conn.ExecContext(ctx, `COMMIT`)
	return err
}

// A read-only server may start before the first upgraded writer. Check in
// the same snapshot as the data, not just at startup or once per connection.
type snapshot struct {
	*sql.Tx
	legacy bool
}

func (s *Store) snapshot(ctx context.Context) (snapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return snapshot{}, err
	}
	var version int
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		tx.Rollback()
		return snapshot{}, err
	}
	if version != 0 && version != 1 {
		tx.Rollback()
		return snapshot{}, errors.New("unsupported context database version")
	}
	return snapshot{tx, version == 0}, nil
}

func (tx snapshot) ackColumns() string {
	if tx.legacy {
		return `0, ''`
	}
	return `handoff_rev, status`
}
