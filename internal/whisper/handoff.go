package whisper

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

// A handoff's state is derived from published entries, never a draft, read
// cursor or reply text. Use the same projection for reads and guarded writes.
const latestAck = ` LEFT JOIN entries a ON a.id=(
	SELECT id FROM entries WHERE thread=h.thread AND kind='ack' AND handoff_rev=h.rev
	ORDER BY rev DESC LIMIT 1)`

// Check the base, target and transition in the INSERT itself. A competing
// append cannot slip between validating the acknowledgement and recording it.
const writeGuard = `
	WHERE ?2=(SELECT coalesce(max(rev),0) FROM entries WHERE thread=?1)
	AND (?4<>'ack' OR EXISTS (
		SELECT 1 FROM entries h` + latestAck + `
		WHERE h.thread=?1 AND h.rev=?7 AND h.kind='handoff' AND h.recipient=?3
		AND ((a.id IS NULL AND ?8 IN ('accepted','declined'))
			OR (a.status='accepted' AND ?8='completed'))))`

func (p Publish) args(agent string) []any {
	return []any{p.Thread, p.Base, agent, p.Kind, p.Text, p.To, p.HandoffRev, p.Status}
}

// Distinguish a rejected transition from a stale base after a guarded insert.
func (p Publish) rejection(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	if p.Kind == "ack" {
		var head int64
		if err := q.QueryRowContext(ctx, `SELECT coalesce(max(rev),0) FROM entries WHERE thread=?`, p.Thread).Scan(&head); err != nil {
			return err
		}
		if head == p.Base {
			return errors.New("invalid acknowledgement: only the named recipient can accept or decline a pending handoff, then complete an accepted one; check whisper_handoffs")
		}
	}
	return ErrConflict
}

type HandoffQuery struct {
	Thread string `json:"thread" jsonschema:"Thread to inspect."`
	To     string `json:"to,omitempty" jsonschema:"Exact recipient label."`
	Status string `json:"status,omitempty" jsonschema:"Filter by pending, accepted, declined or completed."`
	Before int64  `json:"before,omitempty" jsonschema:"Use next_before to fetch older handoffs. Omit or use zero for newest."`
}

type Handoff struct {
	Rev        int64  `json:"handoff_rev"`
	Agent      string `json:"agent"`
	To         string `json:"to"`
	Status     string `json:"status"`
	UpdatedRev int64  `json:"updated_rev"`
}

type HandoffPage struct {
	Thread     string    `json:"thread"`
	Handoffs   []Handoff `json:"handoffs"`
	NextBefore int64     `json:"next_before,omitempty"`
}

func validAck(status string) bool {
	return status == "accepted" || status == "declined" || status == "completed"
}

func (s *Store) Handoffs(ctx context.Context, f HandoffQuery) (HandoffPage, error) {
	if !ValidLabel(f.Thread) || (f.To != "" && !ValidLabel(f.To)) || f.Before < 0 {
		return HandoffPage{}, errors.New("use valid thread and recipient labels and a nonnegative before cursor")
	}
	if f.Status != "" && f.Status != "pending" && !validAck(f.Status) {
		return HandoffPage{}, errors.New("status must be pending, accepted, declined or completed")
	}
	tx, err := s.snapshot(ctx)
	if err != nil {
		return HandoffPage{}, err
	}
	defer tx.Rollback()
	return tx.handoffs(ctx, f, 5, nil)
}

// Only the desktop sidebar requests brief excerpts. The MCP page and watch
// remain metadata-only, including when watch previews the timeline.
func (tx snapshot) handoffs(ctx context.Context, f HandoffQuery, limit int, briefs map[int64]string) (HandoffPage, error) {
	projection := `coalesce(a.status,'pending') AS state, coalesce(a.rev,h.rev) FROM entries h` + latestAck
	if tx.legacy {
		projection = `'pending' AS state, h.rev FROM entries h`
	}
	// Use an indexable upper bound even when paging through a long thread.
	upper := int64(math.MaxInt64)
	if f.Before != 0 {
		upper = f.Before - 1
	}
	rows, err := tx.QueryContext(ctx, `SELECT h.rev,h.agent,h.recipient,CASE WHEN ?6 THEN substr(h.body,1,100) ELSE '' END,`+projection+`
		WHERE h.thread=?1 AND h.kind='handoff' AND h.recipient<>''
		AND (?2='' OR h.recipient=?2) AND (?3='' OR state=?3) AND h.rev<=?4
		ORDER BY h.rev DESC LIMIT ?5`, f.Thread, f.To, f.Status, upper, limit+1, briefs != nil)
	if err != nil {
		return HandoffPage{}, err
	}
	defer rows.Close()
	page := HandoffPage{Thread: f.Thread, Handoffs: []Handoff{}}
	for rows.Next() {
		if len(page.Handoffs) == limit {
			page.NextBefore = page.Handoffs[limit-1].Rev
			break
		}
		var h Handoff
		var brief string
		if err := rows.Scan(&h.Rev, &h.Agent, &h.To, &brief, &h.Status, &h.UpdatedRev); err != nil {
			return HandoffPage{}, err
		}
		if briefs != nil {
			briefs[h.Rev] = brief
		}
		page.Handoffs = append(page.Handoffs, h)
	}
	return page, rows.Err()
}
