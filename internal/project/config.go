package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type client struct{ name, mcp, hooks string }

var clients = []client{
	{"claude", ".mcp.json", ".claude/settings.local.json"},
	{"codex", ".codex/config.toml", ".codex/hooks.json"},
	{"cursor", ".cursor/mcp.json", ""},
	{"gemini", ".gemini/settings.json", ""},
}

type Access string

const (
	absent     Access = "not connected"
	other      Access = "other configuration"
	Writer     Access = "MCP read/write"
	Reader     Access = "MCP read-only"
	ReviewOnly Access = "MCP review-only"
)

func (p Project) serverArgs(c client, access Access) []string {
	agent := c.name
	// Preserve the original desktop reader. Only review mode opts into the
	// same recipient identity as Claude Code, required for linked replies.
	if c.name == "desktop" && access == ReviewOnly {
		agent = "claude"
	}
	args := []string{"-space", p.Space, "-agent", agent}
	if access == ReviewOnly {
		args = append(args, "-review-only")
	} else if access == Reader {
		args = append(args, "-read-only")
	}
	return args
}

func (p Project) spec(c client, access Access) object {
	// JSON and TOML decode arrays into []any.
	var args []any
	for _, arg := range p.serverArgs(c, access) {
		args = append(args, arg)
	}
	spec := object{"command": p.Binary, "args": args}
	if c.name == "muse" {
		spec["transport"], spec["enabled"], spec["mode"] = "stdio", true, "optional"
	}
	if c.name == "claude" || c.name == "cursor" {
		spec["type"] = "stdio"
	}
	return spec
}

func (p Project) serverConfig(c client) (config, error) {
	key := "mcpServers"
	if c.name == "codex" || c.name == "muse" {
		key = "mcp_servers"
	}
	path := c.mcp
	if !filepath.IsAbs(path) {
		path = filepath.Join(p.Root, path)
	}
	e, err := load(path, key)
	if err != nil {
		return e, err
	}
	if c.name == "muse" {
		if e.before == nil {
			e.root["schema_version"] = json.Number("1")
		} else if e.root["schema_version"] != json.Number("1") {
			return e, errors.New("Muse Code requires schema_version 1")
		}
	}
	return e, nil
}

func (p Project) server(c client) (config, Access, error) {
	e, err := p.serverConfig(c)
	if err != nil {
		return e, "", err
	}
	if legacy, _ := e.section["whisper"].(object); isLegacyServer(legacy) {
		return e, other, nil
	}
	value, exists := e.section["ghostplex"]
	if !exists {
		return e, absent, nil
	}
	return e, p.access(c, value), nil
}

func (p Project) access(c client, value any) Access {
	switch {
	case reflect.DeepEqual(value, p.spec(c, Writer)):
		return Writer
	case reflect.DeepEqual(value, p.spec(c, Reader)):
		return Reader
	case reflect.DeepEqual(value, p.spec(c, ReviewOnly)):
		return ReviewOnly
	default:
		return other
	}
}

func (p Project) Connect(name string, access Access, preview bool) (string, error) {
	if isGlobal(name) {
		return "", errors.New("global connections require explicit approval; use ghostplex setup or Desktop → Connections")
	}
	i := slices.IndexFunc(clients, func(c client) bool { return c.name == name })
	if i < 0 {
		return "", errors.New("expected claude, codex, cursor or gemini")
	}
	c := clients[i]
	e, addition, err := p.planServer(c, access)
	if err != nil {
		return "", err
	}
	if e.after == nil {
		return "Already configured: " + e.path, nil
	}
	if preview {
		return fmt.Sprintf("Would add to %s:\n%s", e.path, addition), nil
	}
	if err := e.apply(); err != nil {
		return "", err
	}
	return "Configured " + e.path + ". Review and enable the server in your client.", nil
}

func (p Project) planServer(c client, access Access) (edit, []byte, error) {
	e, state, err := p.server(c)
	if err != nil {
		return edit{}, nil, err
	}
	if access != Reader && access != Writer && access != ReviewOnly {
		return edit{}, nil, errors.New("invalid access mode")
	}
	if state == access {
		return e.edit, nil, nil
	}
	if state != absent {
		return edit{}, nil, fmt.Errorf("%s: existing ghostplex server differs; review it manually before reconnecting", e.path)
	}
	if strings.Contains(p.Space+p.Binary, "${") {
		return edit{}, nil, errors.New("client paths containing ${...} may be expanded; use a different install path")
	}
	spec := p.spec(c, access)
	var addition []byte
	if c.name == "codex" {
		// Append a table rather than discarding comments or reformatting
		// unrelated TOML. Inline tables cannot always be extended.
		data, err := toml.Marshal(spec)
		if err != nil {
			return edit{}, nil, err
		}
		addition = append([]byte("[mcp_servers.ghostplex]\n"), data...)
		e.after = slices.Concat(e.before, []byte("\n"), addition)
		var check object
		if err := toml.Unmarshal(e.after, &check); err != nil {
			return edit{}, nil, fmt.Errorf("%s: cannot append [mcp_servers.ghostplex]: %w", e.path, err)
		}
	} else {
		e.section["ghostplex"] = spec
		if err := e.encodeJSON(); err != nil {
			return edit{}, nil, err
		}
		addition, err = json.MarshalIndent(object{"mcpServers": object{"ghostplex": spec}}, "", "  ")
		if err != nil {
			return edit{}, nil, err
		}
	}
	return e.edit, addition, nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (p Project) hookCommand(c client) string {
	return quote(p.Binary) + " hook -space " + quote(p.Space) + " -agent " + c.name + " -follow"
}

func (p Project) managedHooks(c client, automatic bool) (edit, error) {
	cfg, err := load(filepath.Join(p.Root, c.hooks), "hooks")
	if err != nil {
		return edit{}, err
	}
	cmd := p.hookCommand(c)
	changed, err := ensureHook(cfg, "UserPromptSubmit", cmd)
	if err != nil {
		return edit{}, err
	}
	if automatic {
		added, err := ensureHook(cfg, "Stop", cmd)
		if err != nil {
			return edit{}, err
		}
		changed = changed || added
	}
	if changed {
		err = cfg.encodeJSON()
	}
	return cfg.edit, err
}

func ensureHook(cfg config, event, cmd string) (bool, error) {
	item, err := findHook(cfg, event, cmd)
	if err != nil || item != nil {
		return false, err
	}
	groups, _ := cfg.section[event].([]any)
	entry := object{"type": "command", "command": cmd}
	cfg.section[event] = append(groups, object{"hooks": []any{entry}})
	return true, nil
}

func findHook(cfg config, event, cmd string) (object, error) {
	hooks := cfg.section
	var groups []any
	if value, exists := hooks[event]; exists {
		var ok bool
		groups, ok = value.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: expected %s array", cfg.path, event)
		}
	}
	entry := object{"type": "command", "command": cmd}
	var found object
	for _, g := range groups {
		group, _ := g.(object)
		list, ok := group["hooks"].([]any)
		if !ok {
			return nil, fmt.Errorf("%s: invalid %s hook group", cfg.path, event)
		}
		for _, h := range list {
			item, _ := h.(object)
			command, _ := item["command"].(string)
			if reflect.DeepEqual(item, entry) && found == nil {
				found = item
				continue
			}
			if strings.Contains(command, " hook ") && strings.Contains(command, "-space") {
				return nil, fmt.Errorf("%s: review existing GhostPlex prompt hook before following", cfg.path)
			}
		}
	}
	return found, nil
}
