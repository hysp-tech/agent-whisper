package desktop

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hysp-tech/ghostplex/internal/localdb"
)

// Profiles belong to private chat, not MCP, dispatch, or vendor configuration.
// The same capabilities drive the form and the server-side option allowlist.
type harnessSpec struct {
	Examples, Efforts      []string
	Verbosity, Budget, Web bool
}

var chatHarnesses = map[string]harnessSpec{
	"codex":  {Examples: []string{"gpt-5.3-codex", "gpt-5.4"}, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Verbosity: true, Web: true},
	"claude": {Examples: []string{"sonnet", "opus", "haiku"}, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Budget: true},
	"cursor": {Examples: []string{"auto", "composer-2.5", "gpt-5.3-codex"}, Efforts: []string{"low", "medium", "high", "xhigh"}},
}

type harnessProfile struct {
	Version                  int64
	Model, Effort, Verbosity string
	Budget                   int // Claude's per-run API budget, in whole USD. Zero leaves it unset.
	History                  int // Completed pairs; 0 uses the full bounded history, -1 sends none.
	Timeout                  int // Minutes; 0 uses the five-minute default.
}

func validModelID(name, id string) bool {
	if len(id) > 120 {
		return false
	}
	if name == "claude" {
		id = strings.TrimSuffix(id, "[1m]")
	}
	return chatModel.MatchString(id)
}

func (p harnessProfile) validate(name string) error {
	spec, ok := chatHarnesses[name]
	switch {
	case !ok:
		return errors.New("choose a chat harness")
	case p.Model != "" && !validModelID(name, p.Model):
		return errors.New("enter a model ID or leave it blank for CLI default")
	case p.Effort != "" && !slices.Contains(spec.Efforts, p.Effort):
		return errors.New("choose a supported reasoning effort")
	case name == "cursor" && p.Effort != "" && (p.Model == "" || strings.EqualFold(p.Model, "auto")):
		return errors.New("choose a specific Cursor model for an effort override, or use default effort")
	case p.Verbosity != "" && (!spec.Verbosity || !slices.Contains([]string{"low", "medium", "high"}, p.Verbosity)):
		return errors.New("choose a supported response detail level")
	case p.Budget != 0 && (!spec.Budget || p.Budget < 1 || p.Budget > 100):
		return errors.New("only Claude supports a budget of 1–100 whole USD per reply")
	case !slices.Contains([]int{-1, 0, 2, 5, 10}, p.History):
		return errors.New("choose a valid history limit")
	case !slices.Contains([]int{0, 1, 2, 10, 15}, p.Timeout):
		return errors.New("choose a valid timeout")
	}
	return nil
}

func (p harnessProfile) duration() time.Duration {
	if p.Timeout == 0 {
		return 5 * time.Minute
	}
	return time.Duration(p.Timeout) * time.Minute
}

// Translate typed settings to argv. Never accept arbitrary flags or config keys.
func (p harnessProfile) options(name string) ([]string, error) {
	if err := p.validate(name); err != nil {
		return nil, err
	}
	var args []string
	if p.Effort != "" {
		if name == "cursor" {
			p.Model += "[effort=" + p.Effort + "]"
		} else {
			args = append(args, "--effort", p.Effort)
		}
	}
	if p.Verbosity != "" {
		args = append(args, "--verbosity", p.Verbosity)
	}
	if p.Budget != 0 {
		args = append(args, "--max-budget-usd", strconv.Itoa(p.Budget))
	}
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	return args, nil
}

const profileSchema = `CREATE TABLE IF NOT EXISTS chat_profiles (
 harness TEXT PRIMARY KEY, version INTEGER NOT NULL, model TEXT NOT NULL,
 effort TEXT NOT NULL, verbosity TEXT NOT NULL, budget INTEGER NOT NULL,
 history INTEGER NOT NULL, timeout INTEGER NOT NULL
);`

var profileChanged = errors.New("the harness profile changed in another window; reopen Profiles and review the settings")

// Commit every edited tab together, or none if a different window got there first.
func (s *session) saveProfiles(ctx context.Context, profiles map[string]harnessProfile) error {
	if len(profiles) == 0 {
		return errors.New("choose a harness profile to save")
	}
	for name, p := range profiles {
		if err := p.validate(name); err != nil {
			return err
		}
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A profile can be the first write, before this project has any chats.
	if _, err = tx.ExecContext(ctx, chatSchema+profileSchema); err != nil {
		return err
	}
	for name, p := range profiles {
		var version int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(version),0) FROM chat_profiles WHERE harness=?`, name).Scan(&version); err != nil {
			return err
		}
		if version != p.Version {
			return profileChanged
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO chat_profiles(harness,version,model,effort,verbosity,budget,history,timeout)
			VALUES(?,?,?,?,?,?,?,?)`, name, version+1, p.Model, p.Effort, p.Verbosity, p.Budget, p.History, p.Timeout); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *conversation) loadProfiles(ctx context.Context, db *sql.DB) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='chat_profiles')`).Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT harness,version,model,effort,verbosity,budget,history,timeout FROM chat_profiles`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var p harnessProfile
		if err := rows.Scan(&name, &p.Version, &p.Model, &p.Effort, &p.Verbosity, &p.Budget, &p.History, &p.Timeout); err != nil {
			return err
		}
		if _, ok := chatHarnesses[name]; ok {
			c.Profiles[name] = p
		}
	}
	return rows.Err()
}
