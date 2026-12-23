package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ConnectionCheck contains display data only, never raw client settings.
type ConnectionCheck struct {
	Name, Status, Detail string
	Action               string `json:",omitempty"`
}

type RepairPlan struct {
	Checks  []ConnectionCheck
	Preview string
	project Project
	targets []client
	edits   []edit
}

func (plan *RepairPlan) HasRepairs() bool { return len(plan.targets) != 0 }

// ConnectionDoctor checks only project clients. A manual issue in one client
// doesn't block an independent repair or get included in its verification.
func (p Project) ConnectionDoctor(ctx context.Context) (*RepairPlan, error) {
	binding, err := read(filepath.Join(p.Space, bindingFile))
	if err != nil {
		return nil, err
	}
	b, err := decodeBinding(binding.before)
	if err != nil {
		return nil, errors.New("cannot read follow.json; review Follow settings before repairing connections")
	}
	plan := &RepairPlan{project: p, edits: []edit{binding}}
	var out strings.Builder
	fmt.Fprintf(&out, "Project: %q\nSpace: %q\nExecutable: %q\n", p.Root, p.Space, p.Binary)
	for _, c := range clients {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		check, edits := p.checkConnection(ctx, c, b, &out)
		plan.Checks = append(plan.Checks, check)
		if len(edits) == 0 {
			continue
		}
		plan.targets = append(plan.targets, c)
		plan.edits = append(plan.edits, edits...)
	}
	plan.Preview = out.String()
	return plan, nil
}

func (p Project) checkConnection(ctx context.Context, c client, b Binding, out *strings.Builder) (ConnectionCheck, []edit) {
	review := func(detail string) (ConnectionCheck, []edit) {
		return ConnectionCheck{Name: c.name, Status: "Review", Detail: detail}, nil
	}
	cfg, mode, err := p.server(c)
	if err != nil {
		return review("Cannot safely read " + c.mcp + ". Check its format and file permissions.")
	}
	thread := b.ThreadFor(c.name)
	if mode == absent {
		if thread != "" {
			return review("Follow is on but the server is missing. Choose access in Connections.")
		}
		return ConnectionCheck{Name: c.name, Status: "Not connected", Detail: "Optional. No settings will be added."}, nil
	}
	legacy := mode == other
	old := p
	if legacy {
		var ok bool
		old, mode, ok = p.legacyConnection(c, cfg)
		if !ok || p.renameLegacy(c, &cfg, mode) != nil {
			return review("Check the executable, space and permissions in " + c.mcp + ". No exact managed match.")
		}
	}
	sensitive := b.Auto(c.name) || b.PicksUp(c.name)
	if (sensitive && legacy) || (b.Auto(c.name) && (mode != Writer || b.AutoRoot != p.Root)) ||
		(b.PicksUp(c.name) && b.PickupRoot != p.Root) {
		return review("Review automatic publishing or queue pickup in ghostplex setup before repairing.")
	}
	edits := []edit{cfg.edit}
	var actions []string
	if legacy {
		actions = append(actions, "Upgrade Agent Whisper to GhostPlex")
	}
	if c.hooks != "" && (legacy || thread != "") {
		var hook edit
		if legacy {
			hook, err = p.migrateHooks(c, old, thread != "")
		} else {
			hook, err = p.managedHooks(c, b.Auto(c.name))
		}
		if err != nil {
			return review("Check for custom or conflicting hooks in " + c.hooks + ".")
		}
		if hook.after != nil {
			if sensitive {
				return review("Review automatic publishing or queue pickup in ghostplex setup before restoring hooks.")
			}
			actions = append(actions, "Update Follow hooks")
		}
		edits = append(edits, hook)
	}
	access := string(mode)
	if thread != "" {
		access += " · Follow #" + thread
	}
	if len(actions) > 0 {
		check := ConnectionCheck{Name: c.name, Status: "Repair", Action: strings.Join(actions, " · "), Detail: access + " (unchanged)"}
		fmt.Fprintf(out, "\n%s: %s\n%s\n", c.name, check.Action, check.Detail)
		if legacy {
			fmt.Fprintf(out, "  Previous executable: %q\n", old.Binary)
		}
		for _, e := range edits {
			if e.after != nil {
				fmt.Fprintf(out, "  %q\n", e.path)
			}
		}
		return check, edits
	}
	tools, err := p.checkTools(ctx, c, mode)
	if err != nil {
		return review("Local tool check failed. Use Test in Connections for details.")
	}
	return ConnectionCheck{Name: c.name, Status: "Verified", Detail: fmt.Sprintf("%s · %d local tools", access, len(tools))}, nil
}

func (plan *RepairPlan) Apply(ctx context.Context) (string, error) {
	if !plan.HasRepairs() {
		return "", errors.New("no project repairs to apply")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := applyWithRollback(plan.edits); err != nil {
		return "", err
	}
	report, err := plan.project.doctor(ctx, plan.targets)
	if err != nil {
		return report, fmt.Errorf("settings saved but verification failed: %w", err)
	}
	return report, nil
}
