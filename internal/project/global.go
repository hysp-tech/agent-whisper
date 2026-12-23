package project

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Only an explicit setup request should inspect a global profile.
// The dashboard may recheck it for this space after setup records opt-in.
func (p Project) globalServer(c client) (config, Access, error) {
	cfg, access, err := p.server(c)
	if err != nil {
		if c.name == "muse" {
			return config{}, "", errors.New("cannot safely read Muse Code settings; check settings.json and schema_version 1")
		}
		return config{}, "", errors.New("cannot safely read Claude Desktop settings; check claude_desktop_config.json")
	}
	if access != absent && access != Reader && access != ReviewOnly {
		return config{}, "", fmt.Errorf("%s: existing ghostplex server differs; check its project, executable and permissions before reconnecting", c.mcp)
	}
	return cfg, access, nil
}

func isGlobal(name string) bool { return name == "desktop" || name == "muse" }

func (s *Setup) GlobalAccess(name string) (Access, error) {
	if !isGlobal(name) {
		return "", errors.New("expected a global client")
	}
	c, err := setupClient(name)
	if err != nil {
		return "", err
	}
	_, access, err := s.project.globalServer(c)
	return access, err
}

func (p Project) globalReceipt(name string) string {
	if name == "muse" {
		return filepath.Join(p.Space, "muse-code")
	}
	return filepath.Join(p.Space, "desktop-chat")
}

func (p Project) DashboardGlobal(name string) Access {
	if !isGlobal(name) {
		return ""
	}
	receipt, err := read(p.globalReceipt(name))
	if err != nil || receipt.before == nil {
		return ""
	}
	c, err := setupClient(name)
	if err != nil || string(receipt.before) != c.mcp {
		return other
	}
	_, access, err := p.globalServer(c)
	if err != nil || access == absent {
		return other
	}
	return access
}

func (p Project) planGlobal(c client, access Access) ([]edit, Access, error) {
	if !isGlobal(c.name) || (access != Reader && access != ReviewOnly) {
		return nil, "", errors.New("Global setup supports only read or review access")
	}
	if strings.Contains(p.Space+p.Binary, "${") {
		return nil, "", errors.New("client paths containing ${...} may be expanded; use a different install path")
	}
	cfg, previous, err := p.globalServer(c)
	if err != nil {
		return nil, "", err
	}
	if previous != access {
		// Only an exact managed entry for this binary and space may change mode.
		cfg.section["ghostplex"] = p.spec(c, access)
		if err := cfg.encodeJSON(); err != nil {
			return nil, "", err
		}
	}
	receipt, err := read(p.globalReceipt(c.name))
	if err != nil {
		return nil, "", err
	}
	if string(receipt.before) != c.mcp {
		receipt.after = []byte(c.mcp)
	}
	return []edit{cfg.edit, receipt}, previous, nil
}
