package whisper

import (
	"context"
	"errors"
	"strings"
)

// Delegation is a drafting aid, not a second kind of assignment. The reviewer
// can edit the whole brief; readers never parse it as an executable contract.
type Delegation struct {
	Thread      string `json:"thread" jsonschema:"Thread slug. Prefer separate threads for parallel requests."`
	Base        int64  `json:"base" jsonschema:"Last revision read in this thread, or 0 for a new thread."`
	To          string `json:"to" jsonschema:"One other agent label. Not private. Does not launch a client."`
	Objective   string `json:"objective" jsonschema:"Specific question or outcome requested."`
	Constraints string `json:"constraints" jsonschema:"Scope and limits. The user must separately authorize execution."`
	Evidence    string `json:"evidence" jsonschema:"What the recipient should include in the result."`
}

// Brief formats the supplied sections without adding empty headings. Desktop
// authors can omit constraints and evidence; MCP Delegate still requires both.
func (d Delegation) Brief() string {
	text := "Objective: " + d.Objective
	if strings.TrimSpace(d.Constraints) != "" {
		text += "\nConstraints: " + d.Constraints
	}
	if strings.TrimSpace(d.Evidence) != "" {
		text += "\nEvidence requested: " + d.Evidence
	}
	return text
}

func (s *Store) Delegate(ctx context.Context, d Delegation) (Proposal, error) {
	if !ValidLabel(d.To) || d.To == s.agent {
		return Proposal{}, errors.New("delegate to a different valid agent label")
	}
	if strings.TrimSpace(d.Objective) == "" || strings.TrimSpace(d.Constraints) == "" || strings.TrimSpace(d.Evidence) == "" {
		return Proposal{}, errors.New("objective, constraints and evidence must all be nonblank")
	}
	return s.Propose(ctx, Publish{
		Thread: d.Thread, Base: d.Base, Kind: "handoff", To: d.To,
		Text: d.Brief(),
	})
}

type QueueQuery struct {
	Lane   string `json:"lane,omitempty" jsonschema:"incoming (pending or accepted) or results (completed or declined). Omit for both."`
	Before int64  `json:"before,omitempty" jsonschema:"Older than this queue cursor, newest first. Omit to start."`
	After  *int64 `json:"after,omitempty" jsonschema:"Newer than this queue cursor, oldest first. Use 0 from the beginning. Do not combine with before."`
}

type QueueItem struct {
	Cursor int64  `json:"cursor"`
	Thread string `json:"thread"`
	Lane   string `json:"lane"`
	Handoff
}

type QueuePage struct {
	Agent string      `json:"agent"`
	Items []QueueItem `json:"items"`
	More  bool        `json:"more"`
	// Local pickup can skip unrelated events, even after an empty poll.
	// Never advance to this bound while a forward page has more items.
	SnapshotHead int64 `json:"-"`
}

// Walk the append log by event ID so polling after a recent cursor need not
// revisit old handoffs. Keep only the latest event for each (thread, rev).
// Desktop review marks, private drafts and Follow cursors are not inputs.
const queueEvents = `SELECT e.id,h.thread,h.rev,h.agent,h.recipient,coalesce(a.status,'pending'),e.rev,
	CASE WHEN a.status IN ('completed','declined') THEN 'results' ELSE 'incoming' END AS lane
	FROM entries e JOIN entries h ON h.thread=e.thread AND h.rev=CASE WHEN e.kind='ack' THEN e.handoff_rev ELSE e.rev END` + latestAck + `
	WHERE e.kind IN ('handoff','ack') AND h.kind='handoff' AND h.recipient<>''
	AND e.id=coalesce(a.id,h.id)
	AND ((lane='incoming' AND h.recipient=?1) OR (lane='results' AND h.agent=?1))`

const legacyQueueEvents = `SELECT e.id,e.thread,e.rev,e.agent,e.recipient,'pending',e.rev,'incoming' AS lane
	FROM entries e WHERE e.kind='handoff' AND e.recipient=?1`

func (s *Store) Queue(ctx context.Context, q QueueQuery) (QueuePage, error) {
	if q.Lane != "" && q.Lane != "incoming" && q.Lane != "results" {
		return QueuePage{}, errors.New("lane must be incoming or results")
	}
	if q.Before < 0 || (q.After != nil && (*q.After < 0 || q.Before != 0)) {
		return QueuePage{}, errors.New("use one nonnegative queue cursor: before or after")
	}
	tx, err := s.snapshot(ctx)
	if err != nil {
		return QueuePage{}, err
	}
	defer tx.Rollback()
	page := QueuePage{Agent: s.agent, Items: []QueueItem{}}
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id),0) FROM entries`).Scan(&page.SnapshotHead); err != nil {
		return QueuePage{}, err
	}
	if q.After != nil && *q.After >= page.SnapshotHead {
		return page, nil
	}
	query := queueEvents
	if tx.legacy {
		query = legacyQueueEvents
	}
	query += ` AND (?2='' OR lane=?2)`
	args := []any{s.agent, q.Lane}
	if q.After != nil {
		query += ` AND e.id>?3 ORDER BY e.id ASC`
		args = append(args, *q.After)
	} else {
		if q.Before != 0 {
			query += ` AND e.id<?3`
			args = append(args, q.Before)
		}
		query += ` ORDER BY e.id DESC`
	}
	rows, err := tx.QueryContext(ctx, query+` LIMIT 6`, args...)
	if err != nil {
		return QueuePage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == 5 {
			page.More = true
			break
		}
		var i QueueItem
		if err := rows.Scan(&i.Cursor, &i.Thread, &i.Rev, &i.Agent, &i.To, &i.Status, &i.UpdatedRev, &i.Lane); err != nil {
			return QueuePage{}, err
		}
		page.Items = append(page.Items, i)
	}
	return page, rows.Err()
}
