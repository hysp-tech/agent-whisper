package whisper

import (
	"context"
	"errors"
)

// BoardQuery is a local view, never a command to change a handoff. Each
// column pages by the append ID of the latest published event, not its time.
type BoardQuery struct {
	Thread, To                                   string
	IncludeReviewed                              bool
	PendingBefore, AcceptedBefore, ResultsBefore int64
}

type Board struct {
	Recipients                 []string
	Workloads                  map[string]Workload
	Pending, Accepted, Results BoardLane
}

// Workload counts published assignments across all threads, independent of
// board filters and pages. Results counts only reports awaiting local review.
type Workload struct {
	Pending, Accepted, Results int64
}

type BoardLane struct {
	Total, NextBefore int64
	Cards             []BoardCard
}

type BoardCard struct {
	InboxItem
	Reviewed bool
}

func (b *Board) lane(status string) *BoardLane {
	switch status {
	case "pending":
		return &b.Pending
	case "accepted":
		return &b.Accepted
	default:
		return &b.Results
	}
}

const boardLimit = 8

func (tx snapshot) board(ctx context.Context, a *Activity, work string, q BoardQuery, preview bool) error {
	if (q.Thread != "" && !ValidLabel(q.Thread)) || (q.To != "" && !ValidLabel(q.To)) ||
		q.PendingBefore < 0 || q.AcceptedBefore < 0 || q.ResultsBefore < 0 {
		return errors.New("invalid board filter or cursor")
	}
	b := &Board{Workloads: make(map[string]Workload)}
	a.Board = b
	// Keep the sidebar counts project-wide and the picker independent of
	// pagination, including recipients no longer configured in this project.
	groups, err := tx.QueryContext(ctx, work+`
		SELECT recipient,state,reviewed,count(*),count(*) FILTER (WHERE ?1='' OR thread=?1)
		FROM work GROUP BY recipient,state,reviewed ORDER BY recipient`, q.Thread)
	if err != nil {
		return err
	}
	defer groups.Close()
	for groups.Next() {
		var to, status string
		var reviewed bool
		var total, matching int64
		if err := groups.Scan(&to, &status, &reviewed, &total, &matching); err != nil {
			return err
		}
		if n := len(b.Recipients); n == 0 || b.Recipients[n-1] != to {
			b.Recipients = append(b.Recipients, to)
		}
		if !reviewed {
			load := b.Workloads[to]
			switch status {
			case "pending":
				load.Pending += total
				a.Inbox.Waiting += total
			case "accepted":
				load.Accepted += total
				a.Inbox.Waiting += total
			default:
				load.Results += total
				a.Inbox.Results += total
			}
			b.Workloads[to] = load
		}
		if (q.To == "" || to == q.To) && (!reviewed || q.IncludeReviewed) {
			b.lane(status).Total += matching
		}
	}
	if err := groups.Err(); err != nil {
		return err
	}
	if b.Pending.Total+b.Accepted.Total+b.Results.Total == 0 {
		return nil
	}
	// Rank only IDs and metadata. Join bodies after limiting each lane, so
	// even a long history cannot crowd a smaller lane out of the snapshot.
	rows, err := tx.QueryContext(ctx, work+`, filtered AS (
		SELECT *, CASE WHEN state IN ('completed','declined') THEN 'results' ELSE state END AS lane,
		CASE state WHEN 'pending' THEN ?4 WHEN 'accepted' THEN ?5 ELSE ?6 END AS cursor
		FROM work WHERE (?1='' OR thread=?1) AND (?2='' OR recipient=?2) AND (?3 OR NOT reviewed)
	), ranked AS (
		SELECT *, row_number() OVER (PARTITION BY lane ORDER BY updated DESC) AS position
		FROM filtered WHERE cursor=0 OR updated<cursor
	)
	SELECT w.updated,h.thread,h.rev,u.rev,h.agent,h.recipient,h.kind,w.state,u.created,w.reviewed,
		CASE WHEN ?8 THEN substr(h.body,1,180) ELSE '' END,
		CASE WHEN ?8 AND u.id<>h.id THEN substr(u.body,1,180) ELSE '' END
	FROM ranked w JOIN entries h ON h.id=w.original JOIN entries u ON u.id=w.updated
	WHERE w.position<=?7 ORDER BY w.updated DESC`, q.Thread, q.To, q.IncludeReviewed,
		q.PendingBefore, q.AcceptedBefore, q.ResultsBefore, boardLimit+1, preview)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c BoardCard
		if err := rows.Scan(&c.ID, &c.Thread, &c.Rev, &c.UpdatedRev, &c.Agent, &c.To, &c.Kind,
			&c.Status, &c.Created, &c.Reviewed, &c.Excerpt, &c.Report); err != nil {
			return err
		}
		lane := b.lane(c.Status)
		if len(lane.Cards) == boardLimit {
			lane.NextBefore = lane.Cards[boardLimit-1].ID
		} else {
			lane.Cards = append(lane.Cards, c)
		}
	}
	return rows.Err()
}
