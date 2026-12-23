package follow

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/hysp-tech/agent-whisper/internal/localdb"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// Only managed prompt hooks report checks. A check describes the last session
// to run, not a single shared cursor or acknowledgement by the model.
const diagnosticsSchema = `CREATE TABLE IF NOT EXISTS observations (
	agent TEXT NOT NULL, thread TEXT NOT NULL,
	checked TEXT NOT NULL DEFAULT '', seen INTEGER NOT NULL DEFAULT 0,
	emitted TEXT, first_rev INTEGER, last_rev INTEGER,
	code TEXT NOT NULL DEFAULT '', expires INTEGER, probe TEXT NOT NULL DEFAULT '',
	PRIMARY KEY(agent,thread)
)`

// ArmProbe replaces any previous code for this binding. The code is a
// diagnostic marker, not a credential. MCP never reads this sidecar.
func ArmProbe(space, agent, thread string) (string, error) {
	db, err := localdb.Open(space, "follow.sqlite", false)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.Exec(diagnosticsSchema); err != nil {
		return "", err
	}
	code := rand.Text()[:8]
	_, err = db.Exec(`INSERT INTO observations(agent,thread,code,expires,probe)
		VALUES(?,?,?,unixepoch()+300,'pending') ON CONFLICT(agent,thread) DO UPDATE SET
		code=excluded.code, expires=excluded.expires, probe=excluded.probe`, agent, thread, code)
	return code, err
}

// Claim before writing stdout so two simultaneous prompts cannot both get
// the code. Never hold a database write lock while waiting on the host.
func (b *binding) claimProbe(ctx context.Context) (string, error) {
	if _, err := b.db.ExecContext(ctx, diagnosticsSchema); err != nil {
		return "", err
	}
	var code string
	err := b.db.QueryRowContext(ctx, `UPDATE observations SET probe='output unconfirmed'
		WHERE agent=? AND thread=? AND probe='pending' AND expires>unixepoch() RETURNING code`, b.Agent, b.Thread).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return code, err
}

func (b *binding) recordCheck(ctx context.Context, tx *sql.Tx, seen int64, entries []whisper.Entry, probe string) error {
	var first, last any
	if len(entries) > 0 {
		first, last = entries[0].Rev, entries[len(entries)-1].Rev
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO observations(agent,thread,checked,seen,first_rev,last_rev,emitted)
		VALUES(?1,?2,strftime('%Y-%m-%dT%H:%M:%SZ','now'),?3,?4,?5,
		 CASE WHEN ?4 IS NOT NULL THEN strftime('%Y-%m-%dT%H:%M:%SZ','now') END)
		ON CONFLICT(agent,thread) DO UPDATE SET checked=excluded.checked, seen=excluded.seen,
		first_rev=coalesce(excluded.first_rev,first_rev), last_rev=coalesce(excluded.last_rev,last_rev),
		emitted=coalesce(excluded.emitted,emitted)`, b.Agent, b.Thread, seen, first, last)
	if err != nil || probe == "" {
		return err
	}
	// A new probe may have been armed since claimProbe.
	_, err = tx.ExecContext(ctx, `UPDATE observations SET probe='emitted',code=''
		WHERE agent=? AND thread=? AND code=?`, b.Agent, b.Thread, probe)
	return err
}

type Observation struct {
	Checked, Emitted, Probe string
	Seen, First, Last       int64
	HighestCursor           sql.NullInt64
}

// Inspect must not initialize or migrate the sidecar, even for older installs.
func Inspect(space, agent, thread string) (Observation, error) {
	var o Observation
	if _, err := os.Stat(filepath.Join(space, "follow.sqlite")); errors.Is(err, os.ErrNotExist) {
		return o, nil
	} else if err != nil {
		return o, err
	}
	db, err := localdb.Open(space, "follow.sqlite", true)
	if err != nil {
		return o, err
	}
	defer db.Close()
	var checks, cursors bool
	err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='observations'),
		EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='cursors')`).Scan(&checks, &cursors)
	if err != nil {
		return o, err
	}
	if checks {
		err = db.QueryRow(`SELECT checked,seen,coalesce(emitted,''),coalesce(first_rev,0),coalesce(last_rev,0),
			CASE WHEN probe='pending' AND expires<=unixepoch() THEN 'expired' ELSE probe END
			FROM observations WHERE agent=? AND thread=?`, agent, thread).Scan(&o.Checked, &o.Seen, &o.Emitted, &o.First, &o.Last, &o.Probe)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return o, err
		}
	}
	if cursors && o.Checked == "" {
		if err := db.QueryRow(`SELECT max(seen) FROM cursors WHERE agent=? AND thread=?`, agent, thread).Scan(&o.HighestCursor); err != nil {
			return o, err
		}
	}
	return o, nil
}
