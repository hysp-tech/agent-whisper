package project

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/hysp-tech/ghostplex/internal/follow"
	"github.com/hysp-tech/ghostplex/internal/sac"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Doctor tests this installation, not an agent's running session. Never execute
// a command from the checkout or trigger a prompt hook to test it.
func (p Project) Doctor(ctx context.Context) (string, error) {
	return p.doctor(ctx, clients)
}

func (p Project) doctor(ctx context.Context, targets []client) (string, error) {
	var out strings.Builder
	fmt.Fprintf(&out, "Project: %q\nBinary: %q\n", p.Root, p.Binary)
	failed := false
	fail := func(format string, args ...any) {
		failed = true
		fmt.Fprintf(&out, "ERROR: "+format+"\n", args...)
	}
	b, bindingErr := ReadBinding(p.Space)
	if bindingErr != nil {
		fail("cannot read follow.json; check the binding or rerun 'ghostplex follow THREAD'")
	}
	thread := b.ViewThread("")
	// Check both tables before starting a writer, whose normal startup would
	// otherwise create a missing table and hide the storage problem.
	s, err := sac.Open(p.Space, "local", true)
	if err != nil {
		return out.String(), fmt.Errorf("cannot read context.sqlite: %w", err)
	}
	defer s.Close()
	head, err := s.Head(ctx, thread)
	if err != nil {
		return out.String(), fmt.Errorf("cannot read thread revision: %w", err)
	}
	count, err := s.DraftCount(ctx)
	if err != nil {
		return out.String(), fmt.Errorf("cannot read drafts; check the space or run 'ghostplex init' at the project root to initialize missing tables: %w", err)
	}
	fmt.Fprintf(&out, "Storage: readable | %s at r%d | pending drafts: %d\n\nMCP (fresh stdio servers)\n", thread, head, count)
	configured := 0
	connections := make(map[string]Access)
	for _, c := range targets {
		if isGlobal(c.name) {
			fmt.Fprintf(&out, "%s (global %q): ", c.name, c.mcp)
		} else {
			fmt.Fprintf(&out, "%s (%s): ", c.name, c.mcp)
		}
		_, access, err := p.server(c)
		switch {
		case err != nil:
			fail("cannot parse or safely read client settings; check %q", c.mcp)
		case access == other:
			fail("configuration differs; check binary, space and permissions. For Agent Whisper, preview with ghostplex migrate %s. Not started.", c.name)
		case access == absent && b.ThreadFor(c.name) != "":
			fail("Follow is active but the MCP entry is missing; review settings before reconnecting")
		case access == absent:
			fmt.Fprintf(&out, "not configured; optional: ghostplex connect %s\n", c.name)
		default:
			configured++
			connections[c.name] = access
			tools, err := p.checkTools(ctx, c, access)
			if err != nil {
				fail("%s: %v", access, err)
			} else {
				fmt.Fprintf(&out, "%s | %s\n", access, strings.Join(tools, ", "))
			}
		}
	}
	if configured == 0 && !failed {
		fail("no project servers configured; choose a client with 'ghostplex connect CLIENT'")
	}
	out.WriteString("\nPrompt hooks (recorded activity only)\n")
	if bindingErr != nil {
		out.WriteString("Follow: unknown (invalid binding)\n")
	} else if len(b.Agents) == 0 {
		out.WriteString("Follow: off (optional)\n")
	}
	for _, c := range targets {
		if c.hooks == "" || b.ThreadFor(c.name) == "" {
			continue
		}
		thread := b.ThreadFor(c.name)
		head, err := s.Head(ctx, thread)
		if err != nil {
			return out.String(), err
		}
		fmt.Fprintf(&out, "%s (%s): ", c.name, c.hooks)
		if b.Auto(c.name) && (connections[c.name] != Writer || b.AutoRoot != p.Root) {
			fail("automatic checkpoints require matching writer settings; run 'ghostplex setup' and select receive or off")
			continue
		}
		if b.PicksUp(c.name) && (b.PickupRoot != p.Root || connections[c.name] == "") {
			fail("queue pickup requires matching project settings; check the connection or turn pickup off")
			continue
		}
		e, err := p.managedHooks(c, b.Auto(c.name))
		if err != nil || e.after != nil {
			fail("missing or conflicting hook for %s; review settings with 'ghostplex setup'", thread)
			continue
		}
		o, err := follow.Inspect(p.Space, c.name, thread)
		if err != nil {
			fail("cannot read follow.sqlite")
			continue
		}
		fmt.Fprintf(&out, "following %s", thread)
		if b.Auto(c.name) {
			out.WriteString("; automatic marked checkpoints ON")
		}
		if b.PicksUp(c.name) {
			out.WriteString("; queue pickup ON")
		}
		writeObservation(&out, o, head)
		out.WriteByte('\n')
		if o.Probe == "pending" {
			fmt.Fprintf(&out, "  Ask %s for the probe code without tools before it expires.\n", c.name)
		} else if o.Checked == "" {
			fmt.Fprintf(&out, "  Check hook approval, then test with 'ghostplex probe %s'.\n", c.name)
		} else if o.Probe == "expired" || o.Probe == "output unconfirmed" {
			fmt.Fprintf(&out, "  To verify model receipt, repeat 'ghostplex probe %s'.\n", c.name)
		}
	}
	out.WriteString("\nRunning sessions were not inspected. Hook output does not confirm model receipt.\n")
	if _, ok := connections["desktop"]; ok {
		out.WriteString("Claude Desktop Chat: fully quit and reopen Claude, start a new chat and call ghostplex_resume.\n")
	}
	if _, ok := connections["muse"]; ok {
		out.WriteString("Muse Code: start a new session and check /mcp for ghostplex. This does not configure the Muse app.\n")
	}
	if slices.ContainsFunc(targets, func(c client) bool { return !isGlobal(c.name) }) {
		out.WriteString("Missing tools? Open this exact folder in a local session, review the server and restart the client.\n")
	}
	if failed {
		return out.String(), errors.New("one or more project checks failed")
	}
	return out.String(), nil
}

func (p Project) checkTools(ctx context.Context, c client, access Access) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Binary, p.serverArgs(c, access)...)
	cmd.Dir = p.Root
	client := mcp.NewClient(&mcp.Implementation{Name: "ghostplex-doctor", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return nil, fmt.Errorf("stdio initialization failed; check executable and space permissions: %w", err)
	}
	defer session.Close()
	var actual []string
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("tools/list failed: %w", err)
		}
		actual = append(actual, tool.Name)
	}
	slices.Sort(actual)
	expected := []string{"ghostplex_find", "ghostplex_handoffs", "ghostplex_queue", "ghostplex_resume"}
	if access != Reader {
		expected = append(expected, "ghostplex_delegate", "ghostplex_propose")
	}
	if access == Writer {
		expected = append(expected, "ghostplex_publish")
	}
	slices.Sort(expected)
	if !slices.Equal(actual, expected) {
		return nil, fmt.Errorf("unexpected tools: got %q, expected %q", actual, expected)
	}
	return actual, nil
}
