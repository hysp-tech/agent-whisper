// Package whisper implements one local, shared context space.
package whisper

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hysp-tech/agent-whisper/internal/localdb"
)

var label = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func ValidLabel(s string) bool { return label.MatchString(s) }

var ErrConflict = errors.New("revision_conflict: resume the thread and reconcile changes before publishing")
var errInvalidThread = errors.New("invalid thread")

type Store struct {
	db       *sql.DB
	agent    string
	readOnly bool
}

func Open(dir, agent string, readOnly bool) (*Store, error) {
	if !filepath.IsAbs(dir) || !ValidLabel(agent) {
		return nil, errors.New("provide an absolute -space directory and an -agent label matching " + label.String())
	}
	db, err := localdb.Open(dir, "context.sqlite", readOnly)
	if err != nil {
		return nil, err
	}
	if readOnly {
		_, err = db.Exec(`SELECT 1 FROM entries LIMIT 0`)
	} else {
		err = initialize(db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, agent: agent, readOnly: readOnly}, nil
}

func (s *Store) Close() error { return s.db.Close() }

type Publish struct {
	Thread     string `json:"thread" jsonschema:"Stable thread slug: lowercase letters, digits, dot, underscore or dash; start with a letter or digit; max 64."`
	Base       int64  `json:"base" jsonschema:"Last revision you have read in this thread. Use 0 to create."`
	Kind       string `json:"kind" jsonschema:"message, decision, handoff or ack"`
	Text       string `json:"text" jsonschema:"Approved context only, up to 4096 UTF-8 bytes. Include evidence and any open question."`
	To         string `json:"to,omitempty" jsonschema:"Optional agent label for a handoff. Does not make it private or run the agent."`
	HandoffRev int64  `json:"handoff_rev,omitempty" jsonschema:"For ack only: original targeted handoff revision in this thread, not the latest update."`
	Status     string `json:"status,omitempty" jsonschema:"For ack only: accepted or declined for a pending handoff to you, completed after acceptance. Never infer from reading."`
}

type Entry struct {
	Thread     string `json:"thread"`
	Rev        int64  `json:"rev"`
	Agent      string `json:"agent"`
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	To         string `json:"to,omitempty"`
	Created    string `json:"created"`
	HandoffRev int64  `json:"handoff_rev,omitempty"`
	Status     string `json:"status,omitempty"`
}

const columns = `thread, rev, agent, kind, body, recipient, created, `
const publishedColumns = columns + `handoff_rev, status`

func scan(row interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	err := row.Scan(&e.Thread, &e.Rev, &e.Agent, &e.Kind, &e.Text, &e.To, &e.Created, &e.HandoffRev, &e.Status)
	return e, err
}

func (p Publish) Validate() error {
	if !ValidLabel(p.Thread) || p.Base < 0 {
		return errors.New("invalid thread or base")
	}
	if p.Kind == "ack" {
		if p.HandoffRev < 1 || p.HandoffRev > p.Base || !validAck(p.Status) {
			return errors.New("ack requires handoff_rev between 1 and base, and status accepted, declined or completed")
		}
	} else if p.HandoffRev != 0 || p.Status != "" {
		return errors.New("handoff_rev and status only apply to ack")
	} else if p.Kind != "message" && p.Kind != "decision" && p.Kind != "handoff" {
		return errors.New("kind must be message, decision, handoff or ack")
	}
	if p.To != "" && (p.Kind != "handoff" || !ValidLabel(p.To)) {
		return errors.New("to must be an agent label and only applies to handoffs")
	}
	if !utf8.ValidString(p.Text) || strings.TrimSpace(p.Text) == "" || len(p.Text) > 4096 || strings.ContainsRune(p.Text, 0) {
		return errors.New("text must be nonblank, contain no NUL and fit in 4096 UTF-8 bytes")
	}
	return nil
}

// The check and append must be a single write even across separate stdio processes.
const appendSQL = `INSERT INTO entries(thread,rev,agent,kind,body,recipient,handoff_rev,status)
	SELECT ?1,?2+1,?3,?4,?5,?6,?7,?8` + writeGuard + ` RETURNING ` + publishedColumns

func (s *Store) Publish(ctx context.Context, p Publish) (Entry, error) {
	if s.readOnly {
		return Entry{}, errors.New("read-only space")
	}
	if err := p.Validate(); err != nil {
		return Entry{}, err
	}
	e, err := scan(s.db.QueryRowContext(ctx, appendSQL, p.args(s.agent)...))
	if !errors.Is(err, sql.ErrNoRows) {
		return e, err
	}
	// A client may have lost the reply. Replaying the identical append is safe.
	e, err = scan(s.db.QueryRowContext(ctx, `SELECT `+publishedColumns+` FROM entries WHERE thread=? AND rev=?`, p.Thread, p.Base+1))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Entry{}, err
	}
	if err == nil && e.Agent == s.agent && e.Kind == p.Kind && e.Text == p.Text && e.To == p.To && e.HandoffRev == p.HandoffRev && e.Status == p.Status {
		return e, nil
	}
	return Entry{}, p.rejection(ctx, s.db)
}

type Resume struct {
	Thread string `json:"thread"`
	After  *int64 `json:"after,omitempty" jsonschema:"Omit for the latest five entries. Supply a revision (0 for the beginning) for the next five."`
}

type Page struct {
	Head    int64   `json:"head"`
	Entries []Entry `json:"entries"`
}

func (s *Store) Head(ctx context.Context, thread string) (int64, error) {
	if !ValidLabel(thread) {
		return 0, errInvalidThread
	}
	var head int64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(rev),0) FROM entries WHERE thread=?`, thread).Scan(&head)
	return head, err
}

func (s *Store) Resume(ctx context.Context, r Resume) (Page, error) {
	head, err := s.Head(ctx, r.Thread)
	if err != nil {
		return Page{}, err
	}
	page := Page{Head: head}
	after := max(0, page.Head-5)
	if r.After != nil {
		after = *r.After
	}
	if after < 0 || after > page.Head {
		return Page{}, errors.New("after must be between zero and the thread head")
	}
	// Entries are immutable. Pin the upper bound even if another writer advances the thread.
	page.Entries, err = s.list(ctx, `WHERE thread=? AND rev>? AND rev<=? ORDER BY rev LIMIT 5`, r.Thread, after, page.Head)
	return page, err
}

type Find struct {
	Query string `json:"query,omitempty" jsonschema:"Literal substring of thread or text. Omit to browse recent activity."`
	Agent string `json:"agent,omitempty" jsonschema:"Exact author label"`
	To    string `json:"to,omitempty" jsonschema:"Exact handoff recipient label"`
}

type Matches struct {
	Entries []Entry `json:"entries"`
}

func (s *Store) Find(ctx context.Context, f Find) (Matches, error) {
	if len(f.Query) > 256 || strings.ContainsRune(f.Query, 0) || (f.Agent != "" && !ValidLabel(f.Agent)) || (f.To != "" && !ValidLabel(f.To)) {
		return Matches{}, errors.New("use valid agent labels and a query of at most 256 bytes without NUL")
	}
	entries, err := s.list(ctx, `WHERE (?1='' OR agent=?1) AND (?2='' OR recipient=?2)
		AND (?3='' OR instr(lower(body),lower(?3)) OR instr(thread,lower(?3))) ORDER BY id DESC LIMIT 5`, f.Agent, f.To, f.Query)
	return Matches{Entries: entries}, err
}

func (s *Store) list(ctx context.Context, clause string, args ...any) ([]Entry, error) {
	tx, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+columns+tx.ackColumns()+` FROM entries `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
