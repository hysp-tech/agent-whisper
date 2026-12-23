package whisper

import (
	"context"
	"database/sql"
	"errors"
)

// Drafts are local to the project. No MCP read, follow or search operation
// selects from this table. Only the local reviewer can resolve a draft.
type Draft struct {
	ID             int64
	Agent, Created string
	Publish
}

type Proposal struct {
	ID     int64  `json:"draft_id"`
	Review string `json:"review"`
}

func (s *Store) Propose(ctx context.Context, p Publish) (Proposal, error) {
	return s.propose(ctx, p, "")
}

// ProposeResponse refuses to compete with a fresh reply drafted while an
// authorized desktop run was in progress. Check in the same guarded INSERT.
func (s *Store) ProposeResponse(ctx context.Context, p Publish) (Proposal, error) {
	if p.Kind != "ack" {
		return Proposal{}, errors.New("expected a handoff acknowledgement")
	}
	return s.propose(ctx, p, ` AND NOT EXISTS (SELECT 1 FROM drafts WHERE thread=?1 AND base=?2 AND kind='ack' AND handoff_rev=?7)`)
}

func (s *Store) propose(ctx context.Context, p Publish, guard string) (Proposal, error) {
	if s.readOnly {
		return Proposal{}, errors.New("read-only space")
	}
	if err := p.Validate(); err != nil {
		return Proposal{}, err
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `INSERT INTO drafts(thread,base,agent,kind,body,recipient,handoff_rev,status)
		SELECT ?1,?2,?3,?4,?5,?6,?7,?8`+writeGuard+guard+` RETURNING id`, p.args(s.agent)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if guard != "" {
			return Proposal{}, ErrConflict
		}
		return Proposal{}, p.rejection(ctx, s.db)
	}
	if err != nil {
		return Proposal{}, err
	}
	return Proposal{ID: id, Review: "Not published. Ask the user to open this draft in Agent Whisper Desktop or run whisper review with this draft ID in Terminal."}, nil
}

// DraftCount lets local diagnostics check the draft table without loading its contents.
func (s *Store) DraftCount(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM drafts`).Scan(&count)
	return count, err
}

// A zero ID lists metadata only; never print every draft body by default.
func (s *Store) Drafts(ctx context.Context, id int64) ([]Draft, error) {
	if s.readOnly {
		return nil, errors.New("read-only space")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent,created,thread,base,kind,recipient,handoff_rev,status,CASE WHEN ?1=0 THEN '' ELSE body END
		FROM drafts WHERE ?1=0 OR id=?1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var drafts []Draft
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.Agent, &d.Created, &d.Thread, &d.Base, &d.Kind, &d.To, &d.HandoffRev, &d.Status, &d.Text); err != nil {
			return nil, err
		}
		drafts = append(drafts, d)
	}
	return drafts, rows.Err()
}

// Resolve removes the exact reviewed version and optionally appends the
// approved text in the same transaction. A conflict leaves the draft intact.
func (s *Store) Resolve(ctx context.Context, d Draft, approved *string) (Entry, error) {
	if s.readOnly {
		return Entry{}, errors.New("read-only space")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM drafts WHERE id=? AND agent=? AND created=? AND thread=?
		AND base=? AND kind=? AND recipient=? AND body=? AND handoff_rev=? AND status=?`, d.ID, d.Agent, d.Created, d.Thread, d.Base, d.Kind, d.To, d.Text, d.HandoffRev, d.Status)
	if err != nil {
		return Entry{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Entry{}, err
	} else if n != 1 {
		return Entry{}, errors.New("draft changed or was already resolved; review again")
	}
	var e Entry
	if approved != nil {
		d.Text = *approved
		if err := d.Publish.Validate(); err != nil {
			return Entry{}, err
		}
		e, err = scan(tx.QueryRowContext(ctx, appendSQL, d.args(d.Agent)...))
		if errors.Is(err, sql.ErrNoRows) {
			return Entry{}, d.rejection(ctx, tx)
		}
		if err != nil {
			return Entry{}, err
		}
		if err := bindStep(ctx, tx, d, e); err != nil {
			return Entry{}, err
		}
	}
	return e, tx.Commit()
}

// OriginalHandoff provides the same attribution and evidence to both local reviewers.
func (s *Store) OriginalHandoff(ctx context.Context, d Draft) (Entry, error) {
	after := d.HandoffRev - 1
	page, err := s.Resume(ctx, Resume{Thread: d.Thread, After: &after})
	if err != nil {
		return Entry{}, err
	}
	if len(page.Entries) == 0 || page.Entries[0].Rev != d.HandoffRev || page.Entries[0].Kind != "handoff" || page.Entries[0].To != d.Agent {
		return Entry{}, errors.New("draft does not reference a handoff to this author")
	}
	return page.Entries[0], nil
}
