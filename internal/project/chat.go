package project

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Only an explicit Chat setup request should inspect the global profile.
// The dashboard may recheck it for this space after setup records opt-in.
func (p Project) chatServer(c client) (config, Access, error) {
	cfg, access, err := p.server(c)
	if err != nil {
		return config{}, "", errors.New("cannot safely read Claude Desktop settings; check claude_desktop_config.json")
	}
	if access != absent && access != Reader && access != ReviewOnly {
		return config{}, "", fmt.Errorf("%s: existing whisper server differs; check its project, executable and permissions before reconnecting", c.mcp)
	}
	return cfg, access, nil
}

func (s *Setup) ChatAccess() (Access, error) {
	c, err := setupClient("desktop")
	if err != nil {
		return "", err
	}
	_, access, err := s.project.chatServer(c)
	return access, err
}

// ChatPlan is the same opt-in setup as the terminal, with no other clients
// selected. The web view never supplies a path, executable or server args.
func (p Project) ChatPlan(access Access) (*SetupPlan, error) {
	s, err := p.Discover()
	if err != nil {
		return nil, err
	}
	for i := range s.Choices {
		choice := &s.Choices[i]
		choice.Selected = choice.Name == "desktop"
		if choice.Selected {
			choice.Access = access
		}
	}
	return s.Plan()
}

const chatReceipt = "desktop-chat"

func (p Project) DashboardChat() Access {
	receipt, err := read(filepath.Join(p.Space, chatReceipt))
	if err != nil || receipt.before == nil {
		return ""
	}
	c, err := setupClient("desktop")
	if err != nil || string(receipt.before) != c.mcp {
		return other
	}
	_, access, err := p.chatServer(c)
	if err != nil || access == absent {
		return other
	}
	return access
}

func (p Project) planChat(c client, access Access) ([]edit, Access, error) {
	if access != Reader && access != ReviewOnly {
		return nil, "", errors.New("Desktop Chat supports only read or review access")
	}
	if strings.Contains(p.Space+p.Binary, "${") {
		return nil, "", errors.New("client paths containing ${...} may be expanded; use a different install path")
	}
	cfg, previous, err := p.chatServer(c)
	if err != nil {
		return nil, "", err
	}
	if previous != access {
		// Only an exact managed entry for this binary and space may change mode.
		cfg.section["whisper"] = p.spec(c, access)
		if err := cfg.encodeJSON(); err != nil {
			return nil, "", err
		}
	}
	receipt, err := read(filepath.Join(p.Space, chatReceipt))
	if err != nil {
		return nil, "", err
	}
	if string(receipt.before) != c.mcp {
		receipt.after = []byte(c.mcp)
	}
	return []edit{cfg.edit, receipt}, previous, nil
}
