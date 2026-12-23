package whisper

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Workflows are local groupings of ordinary drafts and published handoffs.
// Never infer membership from a thread prefix, an author or a message body.
const createSteps = `CREATE TABLE IF NOT EXISTS desktop_steps (
	id INTEGER PRIMARY KEY, workflow TEXT NOT NULL, position INTEGER NOT NULL,
	recipient TEXT NOT NULL, thread TEXT NOT NULL, draft INTEGER NOT NULL UNIQUE,
	handoff INTEGER UNIQUE, UNIQUE(workflow,position))`

const stepsExist = `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='desktop_steps')`

type WorkflowTask struct{ To, Focus string }

type WorkflowPlan struct {
	Name, Objective string
	Tasks           []WorkflowTask
}

type Workflow struct {
	Names    []string
	Name     string
	Steps    []WorkflowStep
	Final    *WorkflowStep
	Reviewed int
	Ready    bool
}

type WorkflowStep struct {
	To, Thread, Status, Brief, Report string
	DraftID, Rev, ReplyRev            int64
	Reviewed                          bool
}

// The first write takes the SQLite writer lock. New assignments only use
// empty threads, so independent reviews cannot race for the same base.
func insertStepDraft(ctx context.Context, tx *sql.Tx, thread, to, text string) (int64, error) {
	p := Publish{Thread: thread, To: to, Kind: "handoff", Text: text}
	if err := p.Validate(); err != nil {
		return 0, err
	}
	if !ValidLabel(to) || to == "user" {
		return 0, errors.New("choose another agent")
	}
	// A named empty thread is taken even without entries or pending drafts.
	if _, err := tx.ExecContext(ctx, createThreads); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO drafts(thread,base,agent,kind,body,recipient,handoff_rev,status)
		SELECT ?1,?2,?3,?4,?5,?6,?7,?8`+writeGuard+`
		AND NOT EXISTS(SELECT 1 FROM drafts WHERE thread=?1)
		AND NOT EXISTS(SELECT 1 FROM desktop_threads WHERE name=?1) RETURNING id`, p.args("user")...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("thread #%s is already in use; choose another name", thread)
	}
	return id, err
}

func (s *Store) CreateWorkflow(ctx context.Context, plan WorkflowPlan) error {
	if s.readOnly || s.agent != "user" {
		return errors.New("workflow creation requires the local reviewer")
	}
	if !ValidLabel(plan.Name) || len(plan.Name) > 48 || strings.TrimSpace(plan.Objective) == "" || len(plan.Tasks) < 2 || len(plan.Tasks) > 4 {
		return errors.New("choose a workflow slug of up to 48 characters, an objective and two to four agents")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, createSteps); err != nil {
		return err
	}
	for i, task := range plan.Tasks {
		if strings.TrimSpace(task.Focus) == "" {
			return errors.New("give each agent a focus")
		}
		thread := plan.Name + "-" + task.To
		text := fmt.Sprintf("Objective: %s\nYour focus: %s\nReport findings, supporting evidence and any uncertainties. No edits or commands.", plan.Objective, task.Focus)
		id, err := insertStepDraft(ctx, tx, thread, task.To, text)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO desktop_steps(workflow,position,recipient,thread,draft) VALUES(?,?,?,?,?) ON CONFLICT(workflow,position) DO NOTHING`, plan.Name, i+1, task.To, thread, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return errors.New("workflow already exists")
		}
	}
	return tx.Commit()
}

// Resolve attaches the entry produced by this exact draft, even when the
// reviewer edits the brief or uses Terminal. Discards leave a retryable slot.
func bindStep(ctx context.Context, tx *sql.Tx, d Draft, e Entry) error {
	if d.Agent != "user" || d.Kind != "handoff" {
		return nil
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, stepsExist).Scan(&exists); err != nil || !exists {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE desktop_steps SET handoff=(SELECT id FROM entries WHERE thread=? AND rev=?) WHERE draft=?`, e.Thread, e.Rev, d.ID)
	return err
}

// Only the selected workflow loads published text. No draft bodies are read.
func loadWorkflow(ctx context.Context, tx *sql.Tx, name string, preview bool) (Workflow, error) {
	var w Workflow
	var exists bool
	if err := tx.QueryRowContext(ctx, stepsExist).Scan(&exists); err != nil || !exists {
		return w, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT workflow FROM desktop_steps WHERE position=1 ORDER BY id DESC`)
	if err != nil {
		return w, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return w, err
		}
		w.Names = append(w.Names, n)
	}
	if err := rows.Err(); err != nil {
		return w, err
	}
	if len(w.Names) == 0 {
		return w, nil
	}
	if name == "" {
		name = w.Names[0]
	}
	w.Name = name
	var marks bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='desktop_marks')`).Scan(&marks); err != nil {
		return w, err
	}
	reviewed := "0"
	if marks {
		reviewed = `EXISTS(SELECT 1 FROM desktop_marks WHERE thread=h.thread AND handoff_rev=h.rev AND rev=a.rev)`
	}
	rows, err = tx.QueryContext(ctx, `SELECT s.position,s.recipient,s.thread,s.draft,coalesce(h.rev,0),coalesce(a.rev,0),
		CASE WHEN h.id IS NOT NULL THEN coalesce(a.status,'pending') WHEN d.id IS NOT NULL THEN 'draft' ELSE 'discarded' END,
		CASE WHEN ?2 THEN coalesce(h.body,'') ELSE '' END,CASE WHEN ?2 THEN coalesce(a.body,'') ELSE '' END,`+reviewed+`
		FROM desktop_steps s LEFT JOIN drafts d ON d.id=s.draft LEFT JOIN entries h ON h.id=s.handoff`+latestAck+`
		WHERE s.workflow=?1 ORDER BY s.position`, name, preview)
	if err != nil {
		return w, err
	}
	defer rows.Close()
	completed := false
	for rows.Next() {
		var pos int
		var step WorkflowStep
		if err := rows.Scan(&pos, &step.To, &step.Thread, &step.DraftID, &step.Rev, &step.ReplyRev, &step.Status, &step.Brief, &step.Report, &step.Reviewed); err != nil {
			return w, err
		}
		if pos == 0 {
			w.Final = &step
			continue
		}
		w.Steps = append(w.Steps, step)
		if step.Reviewed {
			w.Reviewed++
		}
		completed = completed || step.Status == "completed"
	}
	if err := rows.Err(); err != nil {
		return w, err
	}
	if len(w.Steps) == 0 {
		return w, errors.New("unknown workflow")
	}
	w.Ready = completed && w.Reviewed == len(w.Steps) && (w.Final == nil || w.Final.Status == "discarded")
	return w, nil
}

// Zero replaces nothing: create the one final synthesis. A positive ID must
// identify a discarded draft, not a live draft or a published assignment.
func (s *Store) DraftWorkflowStep(ctx context.Context, name string, replace int64, p Publish) (int64, error) {
	if s.readOnly || s.agent != "user" || !ValidLabel(name) || p.Kind != "handoff" || p.Base != 0 {
		return 0, errors.New("choose a workflow and a new thread")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := insertStepDraft(ctx, tx, p.Thread, p.To, p.Text)
	if err != nil {
		return 0, err
	}
	w, err := loadWorkflow(ctx, tx, name, false)
	if err != nil {
		return 0, err
	}
	if replace == 0 {
		if !w.Ready || w.Final != nil {
			return 0, errors.New("review all results including declines, with at least one completion, before drafting one synthesis")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO desktop_steps(workflow,position,recipient,thread,draft) VALUES(?,0,?,?,?)`, name, p.To, p.Thread, id)
	} else {
		// A replacement preserves each parallel assignment's recipient. The
		// final reviewer is independent and may be chosen again.
		valid := w.Ready && w.Final != nil && w.Final.DraftID == replace
		for _, step := range w.Steps {
			if step.DraftID == replace && step.Status == "discarded" && step.To == p.To {
				valid = true
			}
		}
		if !valid {
			return 0, errors.New("choose a discarded workflow draft and its assigned agent")
		}
		_, err = tx.ExecContext(ctx, `UPDATE desktop_steps SET draft=?,thread=?,recipient=? WHERE draft=?`, id, p.Thread, p.To, replace)
	}
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}
