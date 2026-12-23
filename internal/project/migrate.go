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

// Migrate switches one managed client in place. Never execute a legacy command,
// create a grant, transfer host approvals or move the underlying space.
func (p Project) Migrate(name string, apply bool) (string, error) {
	c, err := setupClient(name)
	if err != nil {
		return "", err
	}
	if isGlobal(name) {
		receipt, err := read(p.globalReceipt(name))
		if err != nil || string(receipt.before) != c.mcp {
			return "", errors.New("no matching global setup receipt for this space; review global settings manually")
		}
	}
	cfg, err := p.serverConfig(c)
	if err != nil {
		return "", err
	}
	legacy, exists := cfg.section["whisper"]
	if current, present := cfg.section["ghostplex"]; present {
		if !exists && p.access(c, current) != other {
			return "Already configured for GhostPlex.\n", nil
		}
		return "", errors.New("conflicting GhostPlex server; review settings manually")
	}
	spec, _ := legacy.(object)
	command, _ := spec["command"].(string)
	old := p
	old.Binary = command
	mode := old.access(c, legacy)
	base := strings.TrimSuffix(filepath.Base(command), ".exe")
	if !filepath.IsAbs(command) || (base != "whisper" && base != "agent-whisper") || mode == other || (isGlobal(name) && mode == Writer) || strings.Contains(p.Binary+p.Space, "${") {
		return "", fmt.Errorf("%s: no exact managed Agent Whisper connection for this space; review manually", cfg.path)
	}
	delete(cfg.section, "whisper")
	cfg.section["ghostplex"] = p.spec(c, mode)
	if c.name == "codex" {
		err = renameTOML(&cfg, spec, p.spec(c, mode))
	} else {
		err = cfg.encodeJSON()
	}
	if err != nil {
		return "", err
	}
	edits := []edit{cfg.edit}
	if c.hooks != "" {
		hook, err := p.migrateHooks(c, old)
		if err != nil {
			return "", err
		}
		if hook.after != nil {
			edits = append(edits, hook)
		}
	}
	var report strings.Builder
	fmt.Fprintf(&report, "%s: whisper → ghostplex (%s unchanged)\nSpace: %q\nCommand: %q → %q\n", name, mode, p.Space, command, p.Binary)
	for _, e := range edits {
		fmt.Fprintf(&report, "  %q\n", e.path)
	}
	if !apply {
		fmt.Fprintf(&report, "Preview only. Quit the client, then run ghostplex migrate -apply %s.\n", name)
		return report.String(), nil
	}
	for i, e := range edits {
		if err := e.apply(); err != nil {
			// The only possible second write is the hook. Undo the first write
			// only if it is still exactly ours, preserving concurrent user edits.
			if i == 1 {
				undo := edits[0]
				undo.before, undo.after = undo.after, undo.before
				if rollback := undo.apply(); rollback != nil {
					err = errors.Join(err, fmt.Errorf("manual rollback needed: %w", rollback))
				}
			}
			return "", err
		}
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

func (p Project) migrateHooks(c client, old Project) (edit, error) {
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
	if changed {
		err = cfg.encodeJSON()
	}
	return cfg.edit, err
}
