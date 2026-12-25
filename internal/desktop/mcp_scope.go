package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/localdb"
)

// Anchor global registrations to the same private storage home as the project,
// including legacy homes. Never accept a directory from WebKit.
func (s *session) registrySpace(global bool) string {
	space := s.project.Space
	if !global {
		return space
	}
	if parent := filepath.Dir(space); filepath.Base(parent) == "projects" {
		space = filepath.Dir(parent)
	}
	return filepath.Join(space, "global-mcp")
}

func (srv registeredServer) selectionTicket(overrides map[string]string) string {
	if srv.Last == nil || srv.Last.Ticket == "" {
		return ""
	}
	if !srv.global {
		return srv.Last.Ticket
	}
	epoch := overrides[srv.ID]
	if epoch == "off" {
		return ""
	}
	return "g/" + epoch + "/" + srv.Last.Ticket
}

type mcpUsage struct {
	Counts  map[string]int
	Default string
}

// Only count pinned selections in this project, never look inside other projects.
func (s *session) mcpUsage(ctx context.Context) (mcpUsage, error) {
	result := mcpUsage{Counts: map[string]int{}}
	if _, err := os.Stat(filepath.Join(s.project.Space, chatFile)); errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	db, err := localdb.Open(s.project.Space, chatFile, true)
	if err != nil {
		return result, err
	}
	defer db.Close()
	if ok, err := hasToolColumn(ctx, db, "mcp"); err != nil || !ok {
		return result, err
	}
	rows, err := db.QueryContext(ctx, `SELECT thread,mcp FROM chat_tools WHERE mcp<>''`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var thread, selection string
		if err := rows.Scan(&thread, &selection); err != nil {
			return result, err
		}
		if thread == "" {
			result.Default = selection
			continue
		}
		seen := map[string]bool{}
		for _, pair := range strings.Split(selection, "\n") {
			ticket, _, ok := strings.Cut(pair, ":")
			if ok && !seen[ticket] {
				result.Counts[ticket]++
				seen[ticket] = true
			}
		}
	}
	return result, rows.Err()
}

// Editing the manager's defaults does not pin the open thread, change other
// tools, or grant access to any chat that already has messages.
func (s *session) setMCPDefaults(ctx context.Context, r request) error {
	if _, err := s.resolveTools(ctx, r.Tools.MCP); err != nil {
		return err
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
	if err = ensureTools(ctx, tx); err != nil {
		return err
	}
	_, def, err := policies(ctx, tx, "")
	if err != nil {
		return err
	}
	if def.MCP != r.PreviousTools.MCP {
		return toolsChanged
	}
	def = def.withMCP(r.Tools.MCP)
	if !def.valid() {
		return toolsChanged
	}
	if err = writePolicy(ctx, tx, "", def); err != nil {
		return err
	}
	return tx.Commit()
}

// The quick picker doesn't show Web or Python. Never copy those hidden
// settings from the current thread into the defaults for other threads.
func (p toolPolicy) withMCP(selection string) toolPolicy {
	if selection == p.MCP {
		return p
	}
	p.MCP = selection
	switch {
	case p.MCP != "" || p.Python:
		p.Mode = "custom"
	case p.Web:
		p.Mode = "research"
	default:
		p.Mode = ""
	}
	return p
}
