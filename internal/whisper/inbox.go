package whisper

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

// Inbox is desktop-local. Counts span the space, even on a thread page.
// Only an explicit filter loads excerpts from other threads.
type Inbox struct {
	New, Waiting, Results int64
	Reviewed              bool // focused handoff only
	Filter                string
	Items                 []InboxItem
	NextBefore            int64
}

type InboxItem struct {
	ID, Rev, UpdatedRev      int64
	Thread, Agent, To        string
	Kind, Status             string
	Created, Excerpt, Report string
}

// Zero handoff_rev is a per-thread high-water mark. Positive keys record
// review of exactly one terminal reply. Neither is an agent read receipt.
const createMarks = `CREATE TABLE IF NOT EXISTS desktop_marks (
	thread TEXT NOT NULL, handoff_rev INTEGER NOT NULL, rev INTEGER NOT NULL,
	PRIMARY KEY(thread,handoff_rev))`

func (s *Store) MarkSeen(ctx context.Context, through map[string]int64) error {
	return s.mark(ctx, through, 0)
}

func (s *Store) ReviewResult(ctx context.Context, thread string, handoff, reply int64) error {
	if handoff <= 0 {
		return errors.New("select a targeted handoff")
	}
	return s.mark(ctx, map[string]int64{thread: reply}, handoff)
}

// Pin the revisions from the displayed snapshot, not today's heads. An older
// window cannot undo a newer mark, and a bad batch cannot partially apply.
func (s *Store) mark(ctx context.Context, through map[string]int64, handoff int64) error {
	if s.readOnly {
		return errors.New("read-only space")
	}
	if len(through) == 0 {
		return errors.New("select activity to mark")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, createMarks); err != nil {
		return err
	}
	for thread, rev := range through {
		if !ValidLabel(thread) || rev <= 0 {
			return errors.New("invalid thread or revision")
		}
		var saved int64
		err := tx.QueryRowContext(ctx, `INSERT INTO desktop_marks(thread,handoff_rev,rev)
			SELECT thread,?2,rev FROM entries WHERE thread=?1 AND rev=?3
			AND (?2=0 OR (kind='ack' AND handoff_rev=?2 AND status IN ('completed','declined')))
			ON CONFLICT(thread,handoff_rev) DO UPDATE SET rev=max(rev,excluded.rev)
			RETURNING rev`, thread, handoff, rev).Scan(&saved)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("entry or terminal reply not found")
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Reuse the protocol's latest-ack projection. An assignment leaves Waiting
// only after a terminal acknowledgement, not after a read or a proposal.
const assignments = `, work AS (
	SELECT h.id AS original, coalesce(a.id,h.id) AS updated, coalesce(a.status,'pending') AS state,
	h.thread, h.recipient, m.rev IS NOT NULL AS reviewed
	FROM entries h` + latestAck + `
	LEFT JOIN marks m ON m.thread=h.thread AND m.handoff_rev=h.rev
	WHERE h.kind='handoff' AND h.recipient<>'')`

const inboxLimit = 20

func (tx snapshot) desktop(ctx context.Context, a *Activity, page DesktopPage, preview bool) error {
	box := &a.Inbox
	box.Filter = page.InboxFilter
	switch box.Filter {
	case "", "new", "waiting", "results":
	default:
		return errors.New("invalid inbox filter")
	}
	// Polling must work on pre-inbox databases without creating a table or
	// upgrading a legacy space. Only an explicit mark creates desktop_marks.
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='desktop_marks')`).Scan(&exists); err != nil {
		return err
	}
	marks := `WITH marks(thread,handoff_rev,rev) AS (SELECT '',0,0 WHERE 0)`
	if exists {
		marks = `WITH marks AS (SELECT * FROM desktop_marks)`
	}
	threads, err := tx.threads(ctx, a.Thread, marks, preview)
	if err != nil {
		return err
	}
	a.Threads = threads
	for _, t := range threads {
		box.New += t.Head - t.Seen
		if t.Name == a.Thread {
			a.Head = t.Head
		}
	}
	work := assignments
	if tx.legacy {
		work = `, work AS (SELECT id AS original,id AS updated,'pending' AS state,thread,recipient,0 AS reviewed
			FROM entries WHERE kind='handoff' AND recipient<>'')`
	}
	if page.Board != nil {
		if box.Filter != "" {
			return errors.New("choose a single desktop view")
		}
		// Keep an inspected exchange pinned even when publication moves its
		// card off the current page or a local review hides it.
		if a.HandoffRev != 0 {
			if err := tx.QueryRowContext(ctx, marks+` SELECT EXISTS(SELECT 1 FROM marks WHERE thread=? AND handoff_rev=?)`,
				a.Thread, a.HandoffRev).Scan(&box.Reviewed); err != nil {
				return err
			}
		}
		return tx.board(ctx, a, marks+work, *page.Board, preview)
	}
	if err := tx.QueryRowContext(ctx, marks+work+`
		SELECT count(*) FILTER (WHERE state IN ('pending','accepted')),
		count(*) FILTER (WHERE state IN ('completed','declined')),
		EXISTS(SELECT 1 FROM marks WHERE thread=? AND handoff_rev=? AND handoff_rev>0)
		FROM work WHERE NOT reviewed`, a.Thread, a.HandoffRev).Scan(&box.Waiting, &box.Results, &box.Reviewed); err != nil {
		return err
	}
	if box.Filter == "" || (box.Filter == "new" && box.New == 0) ||
		(box.Filter == "waiting" && box.Waiting == 0) || (box.Filter == "results" && box.Results == 0) {
		return nil
	}
	upper := int64(math.MaxInt64)
	if page.InboxBefore != 0 {
		upper = page.InboxBefore - 1
	}
	// Page by immutable space-wide append ID, never a timestamp or a
	// thread-local revision. Work is ordered by its most recent response.
	var rows *sql.Rows
	if box.Filter == "new" {
		status := "e.status"
		if tx.legacy {
			status = "''"
		}
		rows, err = tx.QueryContext(ctx, marks+`
			SELECT e.id,e.thread,e.rev,e.rev,e.agent,e.recipient,e.kind,`+status+`,e.created,
			CASE WHEN ?1 THEN substr(e.body,1,180) ELSE '' END,''
			FROM entries e LEFT JOIN marks m ON m.thread=e.thread AND m.handoff_rev=0
			WHERE e.id<=?2 AND e.rev>coalesce(m.rev,0) ORDER BY e.id DESC LIMIT ?3`, preview, upper, inboxLimit+1)
	} else {
		rows, err = tx.QueryContext(ctx, marks+work+`
			SELECT w.updated,h.thread,h.rev,u.rev,h.agent,h.recipient,h.kind,w.state,u.created,
			CASE WHEN ?1 THEN substr(h.body,1,180) ELSE '' END,
			CASE WHEN ?1 AND u.id<>h.id THEN substr(u.body,1,180) ELSE '' END
			FROM work w JOIN entries h ON h.id=w.original JOIN entries u ON u.id=w.updated
			WHERE NOT w.reviewed AND w.updated<=?2 AND (w.state IN ('completed','declined'))=?4
			ORDER BY w.updated DESC LIMIT ?3`, preview, upper, inboxLimit+1, box.Filter == "results")
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(box.Items) == inboxLimit {
			box.NextBefore = box.Items[inboxLimit-1].ID
			break
		}
		var i InboxItem
		if err := rows.Scan(&i.ID, &i.Thread, &i.Rev, &i.UpdatedRev, &i.Agent, &i.To, &i.Kind, &i.Status, &i.Created, &i.Excerpt, &i.Report); err != nil {
			return err
		}
		box.Items = append(box.Items, i)
	}
	return rows.Err()
}
