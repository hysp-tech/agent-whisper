package sac

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
)

// Activity is a local diagnostic view, not part of the MCP protocol. The
// pending queue spans the whole space; the shared history is for one thread.
type Activity struct {
	Inbox         Inbox
	Workflow      *Workflow `json:",omitempty"`
	Board         *Board    `json:",omitempty"`
	Thread        string
	Threads       []ThreadSummary
	Head          int64
	HandoffRev    int64 // nonzero: Entries contains the brief and its published replies
	Entries       []Entry
	Tracking      HandoffPage
	Briefs        map[int64]string // desktop excerpts keyed by original revision
	LastPublished map[string]Contribution
	LastPost      map[string]string // desktop: most recent post across all threads
	Pending       int64
	Drafts        []DraftSummary
}

type ThreadSummary struct {
	ThreadSettings
	Name string
	Head int64
	Seen int64 // desktop only, independent of Follow
}

// DesktopPage pins each list independently. HandoffRev selects a single
// exchange instead of a history page, or pins it alongside the board or workflow. The
// selected thread is independent of the board's optional thread filter.
type DesktopPage struct {
	Before, HandoffsBefore int64
	HandoffRev             int64
	InboxFilter            string // empty selects the normal thread view
	InboxBefore            int64
	Workflow               *string     // empty selects latest workflow
	Board                  *BoardQuery // nil unless viewing the project board
}

type Contribution struct {
	Rev     int64
	Created string
}

type DraftSummary struct {
	HandoffRev              int64
	Status                  string
	ID, Base, Head          int64
	Thread, Agent, Kind, To string
}

// Activity takes one short SQLite snapshot so an approval cannot appear both
// pending and published. Never select draft text, even when previewing entries.
func (s *Store) Activity(ctx context.Context, thread string, preview bool, agents ...string) (Activity, error) {
	return s.ReadActivity(ctx, thread, preview, nil, agents...)
}

// ReadActivity also supports the desktop view, with a thread index, paged
// history and the entire draft queue. Keep all lists on the same snapshot.
func (s *Store) ReadActivity(ctx context.Context, thread string, preview bool, page *DesktopPage, agents ...string) (Activity, error) {
	if !ValidLabel(thread) {
		return Activity{}, errInvalidThread
	}
	tx, err := s.snapshot(ctx)
	if err != nil {
		return Activity{}, err
	}
	defer tx.Rollback()
	a := Activity{Thread: thread}
	entries, handoffs, drafts := 5, 3, 3
	upper := int64(math.MaxInt64)
	query := HandoffQuery{Thread: thread}
	if page != nil {
		if page.Workflow != nil && (page.Board != nil || page.InboxFilter != "") {
			return Activity{}, errors.New("choose a single desktop view")
		}
		if page.Before < 0 || page.HandoffsBefore < 0 || page.HandoffRev < 0 || page.InboxBefore < 0 {
			return Activity{}, errors.New("invalid page cursor")
		}
		entries, handoffs, drafts = 20, 8, -1
		if page.Before != 0 {
			upper = page.Before - 1
		}
		query.Before = page.HandoffsBefore
		a.HandoffRev = page.HandoffRev
		if err := tx.desktop(ctx, &a, *page, preview); err != nil {
			return Activity{}, err
		}
		if page.Workflow != nil {
			w, err := loadWorkflow(ctx, tx.Tx, *page.Workflow, preview)
			if err != nil {
				return Activity{}, err
			}
			a.Workflow = &w
		}
		if len(agents) > 0 {
			a.LastPost = make(map[string]string)
			for _, agent := range agents {
				var created string
				err := tx.QueryRowContext(ctx, `SELECT created FROM entries WHERE agent=? ORDER BY id DESC LIMIT 1`, agent).Scan(&created)
				if err == nil {
					a.LastPost[agent] = created
				} else if !errors.Is(err, sql.ErrNoRows) {
					return Activity{}, err
				}
			}
		}
	}
	if err := tx.draftQueue(ctx, &a, drafts); err != nil {
		return Activity{}, err
	}
	if a.Inbox.Filter != "" || ((a.Board != nil || a.Workflow != nil) && a.HandoffRev == 0) {
		return a, nil
	}
	if err := tx.readEntries(ctx, &a, preview, upper, entries); err != nil {
		return Activity{}, err
	}
	if a.Board != nil || a.Workflow != nil {
		return a, nil // No thread sidebar or unrelated posts in the inspector.
	}
	if page != nil && preview {
		a.Briefs = make(map[int64]string)
	}
	a.Tracking, err = tx.handoffs(ctx, query, handoffs, a.Briefs)
	if err != nil {
		return Activity{}, err
	}
	a.LastPublished = make(map[string]Contribution)
	for _, agent := range agents {
		var c Contribution
		err := tx.QueryRowContext(ctx, `SELECT rev,created FROM entries WHERE thread=? AND agent=? ORDER BY rev DESC LIMIT 1`, thread, agent).Scan(&c.Rev, &c.Created)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Activity{}, err
		}
		a.LastPublished[agent] = c
	}
	return a, nil
}

// PublishedExchange reads only the selected handoff and its replies. Capsule
// previews refresh as the user types; avoid loading the whole desktop inbox,
// local thread settings or draft queue for each edit.
func (s *Store) PublishedExchange(ctx context.Context, thread string, rev int64) (Page, error) {
	if !ValidLabel(thread) || rev < 1 {
		return Page{}, errors.New("select a published handoff")
	}
	tx, err := s.snapshot(ctx)
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	a := Activity{Thread: thread, HandoffRev: rev}
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(rev),0) FROM entries WHERE thread=?`, thread).Scan(&a.Head); err != nil {
		return Page{}, err
	}
	if err := tx.readEntries(ctx, &a, true, 0, 0); err != nil {
		return Page{}, err
	}
	return Page{Head: a.Head, Entries: a.Entries}, nil
}

func (tx snapshot) readEntries(ctx context.Context, a *Activity, preview bool, upper int64, limit int) error {
	var err error
	selectEntry := `SELECT thread,rev,agent,kind,CASE WHEN ?1 THEN body ELSE '' END,recipient,created,` + tx.ackColumns() + ` FROM entries WHERE thread=?2`
	var rows *sql.Rows
	if a.HandoffRev == 0 {
		rows, err = tx.QueryContext(ctx, selectEntry+` AND rev<=?3 ORDER BY rev DESC LIMIT ?4`, preview, a.Thread, upper, limit)
	} else {
		// Two indexed lookups, not a scan of everything since the brief.
		q := selectEntry + ` AND rev=?3 AND kind='handoff' AND recipient<>''`
		if !tx.legacy {
			q += ` UNION ALL ` + selectEntry + ` AND kind='ack' AND handoff_rev=?3`
		}
		rows, err = tx.QueryContext(ctx, q+` ORDER BY rev DESC`, preview, a.Thread, a.HandoffRev)
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return err
		}
		a.Entries = append(a.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(a.Entries) > 0 {
		a.Head = max(a.Head, a.Entries[0].Rev)
		slices.Reverse(a.Entries)
	}
	if a.HandoffRev != 0 && (len(a.Entries) == 0 || a.Entries[0].Rev != a.HandoffRev) {
		return errors.New("targeted handoff not found on this thread")
	}
	return nil
}

func (tx snapshot) draftQueue(ctx context.Context, a *Activity, drafts int) error {
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM drafts`).Scan(&a.Pending); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,thread,agent,kind,recipient,base,`+tx.ackColumns()+`,
		(SELECT coalesce(max(rev),0) FROM entries WHERE thread=d.thread)
		FROM drafts d ORDER BY id DESC LIMIT ?`, drafts)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d DraftSummary
		if err := rows.Scan(&d.ID, &d.Thread, &d.Agent, &d.Kind, &d.To, &d.Base, &d.HandoffRev, &d.Status, &d.Head); err != nil {
			return err
		}
		a.Drafts = append(a.Drafts, d)
	}
	return rows.Err()
}

func (tx snapshot) threads(ctx context.Context, selected, marks string, preview bool) ([]ThreadSummary, error) {
	var exists, labels bool
	if err := tx.QueryRowContext(ctx, threadSchema).Scan(&exists, &labels); err != nil {
		return nil, err
	}
	metadata := `, settings(name,description,pinned,archived,version,display_name) AS (SELECT '','',0,0,0,'' WHERE 0)`
	if exists && !labels {
		metadata = `, settings AS (SELECT *, '' AS display_name FROM desktop_threads)`
	} else if exists {
		metadata = `, settings AS (SELECT * FROM desktop_threads)`
	}
	rows, err := tx.QueryContext(ctx, marks+metadata+` SELECT t.thread, max(head), coalesce(m.rev,0),
		CASE WHEN ?2 THEN coalesce(s.display_name,'') ELSE '' END,
		CASE WHEN ?2 THEN coalesce(s.description,'') ELSE '' END, coalesce(s.pinned,0), coalesce(s.archived,0), coalesce(s.version,0) FROM (
		SELECT thread, max(rev) AS head FROM entries GROUP BY thread
		UNION ALL SELECT DISTINCT thread, 0 FROM drafts
		UNION ALL SELECT name,0 FROM settings
		UNION ALL SELECT ?1, 0 UNION ALL SELECT 'main', 0
	) t LEFT JOIN marks m ON m.thread=t.thread AND m.handoff_rev=0
	LEFT JOIN settings s ON s.name=t.thread
	GROUP BY t.thread ORDER BY coalesce(s.pinned,0) DESC, t.thread <> 'main', t.thread`, selected, preview)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var threads []ThreadSummary
	for rows.Next() {
		var t ThreadSummary
		if err := rows.Scan(&t.Name, &t.Head, &t.Seen, &t.DisplayName, &t.Description, &t.Pinned, &t.Archived, &t.Version); err != nil {
			return nil, err
		}
		threads = append(threads, t)
	}
	return threads, rows.Err()
}

// PublishedPosts returns only immutable, published entries for a desktop
// selection. through pins a page while other agents append to the thread.
func (s *Store) PublishedPosts(ctx context.Context, thread string, through int64, limit int, revisions []int64) ([]Entry, error) {
	if !ValidLabel(thread) || through < 1 || limit < 1 || limit > 200 || len(revisions) > limit {
		return nil, errors.New("select at most 200 published posts")
	}
	clause := `WHERE thread=? AND rev<=?`
	args := []any{thread, through}
	if len(revisions) > 0 {
		clause += ` AND rev IN (?` + strings.Repeat(",?", len(revisions)-1) + `)`
		for _, rev := range revisions {
			args = append(args, rev)
		}
	}
	entries, err := s.list(ctx, clause+` ORDER BY rev DESC LIMIT ?`, append(args, limit)...)
	if err == nil && len(revisions) > 0 && len(entries) != len(revisions) {
		return nil, errors.New("check selected revisions")
	}
	slices.Reverse(entries)
	return entries, err
}
