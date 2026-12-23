package project

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// A server named whisper may instead be an unrelated transcription tool.
func isLegacyServer(spec object) bool {
	args, _ := spec["args"].([]any)
	for _, arg := range args {
		if arg == "-space" {
			return true
		}
	}
	return false
}

// Match only the old generated entry for this space. Never use the command
// from a profile to launch a process, even for verification.
func (p Project) legacyConnection(c client, cfg config) (Project, Access, bool) {
	if _, present := cfg.section["ghostplex"]; present {
		return Project{}, "", false
	}
	legacy := cfg.section["whisper"]
	spec, _ := legacy.(object)
	command, _ := spec["command"].(string)
	old := p
	old.Binary = command
	mode := old.access(c, legacy)
	base := strings.TrimSuffix(filepath.Base(command), ".exe")
	if !filepath.IsAbs(command) || (base != "whisper" && base != "agent-whisper") || mode == other || (isGlobal(c.name) && mode == Writer) || strings.Contains(p.Binary+p.Space, "${") {
		return Project{}, "", false
	}
	return old, mode, true
}

func (p Project) renameLegacy(c client, cfg *config, mode Access) error {
	spec, _ := cfg.section["whisper"].(object)
	delete(cfg.section, "whisper")
	cfg.section["ghostplex"] = p.spec(c, mode)
	if c.name == "codex" {
		return renameTOML(cfg, spec, p.spec(c, mode))
	}
	return cfg.encodeJSON()
}

// Migrate switches one managed client in place. Never execute a legacy command,
// create a grant, transfer host approvals or move the underlying space.
func (p Project) Migrate(name string, apply bool) (string, error) {
	c, err := setupClient(name)
	if err != nil {
		return "", err
	}
	if isGlobal(name) {
		if _, err := p.migrationReceipt(c); err != nil {
			return "", err
		}
	}
	cfg, err := p.serverConfig(c)
	if err != nil {
		return "", err
	}
	_, exists := cfg.section["whisper"]
	if current, present := cfg.section["ghostplex"]; present {
		if !exists && p.access(c, current) != other {
			return "Already configured for GhostPlex.\n", nil
		}
		return "", errors.New("conflicting GhostPlex server; review settings manually")
	}
	old, mode, ok := p.legacyConnection(c, cfg)
	if !ok {
		return "", fmt.Errorf("%s: no exact managed Agent Whisper connection for this space; review manually", cfg.path)
	}
	if err := p.renameLegacy(c, &cfg, mode); err != nil {
		return "", err
	}
	edits := []edit{cfg.edit}
	if c.hooks != "" {
		hook, err := p.migrateHooks(c, old, false)
		if err != nil {
			return "", err
		}
		if hook.after != nil {
			edits = append(edits, hook)
		}
	}
	var report strings.Builder
	fmt.Fprintf(&report, "%s: whisper → ghostplex (%s unchanged)\nSpace: %q\nCommand: %q → %q\n", name, mode, p.Space, old.Binary, p.Binary)
	for _, e := range edits {
		fmt.Fprintf(&report, "  %q\n", e.path)
	}
	if !apply {
		fmt.Fprintf(&report, "Preview only. Quit the client, then run ghostplex migrate -apply %s.\n", name)
		return report.String(), nil
	}
	if err := applyWithRollback(edits); err != nil {
		return "", err
	}
	report.WriteString("Migrated. Review the new server and hooks in the client, then restart it.\n")
	return report.String(), nil
}

// Only replace a generated table, preserving unrelated comments and layout.
// Reparse the result to rule out matches inside strings or other TOML values.
func renameTOML(cfg *config, before, after object) error {
	table := func(name string, spec object) ([]byte, error) {
		data, err := toml.Marshal(spec)
		return append([]byte("[mcp_servers."+name+"]\n"), data...), err
	}
	from, err := table("whisper", before)
	if err != nil {
		return err
	}
	to, err := table("ghostplex", after)
	if err != nil {
		return err
	}
	cfg.after = bytes.Replace(cfg.before, from, to, 1)
	var check object
	if err := toml.Unmarshal(cfg.after, &check); err != nil || !reflect.DeepEqual(check, cfg.root) {
		return errors.New("expected an unmodified managed Codex table; review config.toml manually")
	}
	return nil
}

func (p Project) migrateHooks(c client, old Project, restoreReceive bool) (edit, error) {
	cfg, err := load(filepath.Join(p.Root, c.hooks), "hooks")
	if err != nil {
		return edit{}, err
	}
	changed := false
	for _, event := range []string{"UserPromptSubmit", "Stop"} {
		hook, err := findHook(cfg, event, old.hookCommand(c))
		if err != nil {
			return edit{}, err
		}
		if hook != nil {
			hook["command"] = p.hookCommand(c)
			changed = true
		}
	}
	if restoreReceive {
		added, err := ensureHook(cfg, "UserPromptSubmit", p.hookCommand(c))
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
