package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hysp-tech/agent-whisper/internal/project"
)

func runSetup(preview bool) error {
	p, err := project.SetupTarget()
	if err != nil {
		return err
	}
	s, err := p.Discover()
	if err != nil {
		return err
	}
	if preview {
		return guide(s, nil, os.Stdout)
	}
	// As with draft review, a piped answer must not grant access.
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("setup requires a terminal; use 'whisper setup -dry-run' to preview")
	}
	defer tty.Close()
	return guide(s, bufio.NewScanner(tty), tty)
}

// A nil input previews defaults only; that path never reaches Apply.
func guide(s *project.Setup, in *bufio.Scanner, out io.Writer) error {
	fmt.Fprintln(out, "Agent Whisper  /  Connect and verify\n\nChoose clients  [x] selected by default")
	var defaults []string
	for _, c := range s.Choices {
		check := " "
		if c.Selected {
			check = "x"
			defaults = append(defaults, c.Name)
		}
		status := "not detected"
		if c.Detected {
			status = "detected"
		}
		if c.Configured() {
			status = string(c.Existing)
		} else if c.Conflict() {
			status = "check existing settings"
		}
		fmt.Fprintf(out, "  [%s] %-8s %-38s %s\n", check, c.Name, c.Label, status)
	}
	if in == nil && len(defaults) == 0 {
		fmt.Fprintln(out, "No clients selected by default. Run 'whisper setup' and enter a client name from the list.\nDry run. Nothing was changed or started.")
		return nil
	}
	if in != nil {
		fmt.Fprintln(out, "\nUnselected connections are unchanged. Type q to cancel.")
		if err := choose(s, in, out, strings.Join(defaults, " ")); err != nil {
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(out, "Cancelled. No changes made.")
				return nil
			}
			return err
		}
	}
	plan, err := s.Plan()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(out, plan.Preview); err != nil {
		return err
	}
	if in == nil {
		fmt.Fprintln(out, "Dry run. Nothing was changed or started.")
		return nil
	}
	if _, err := fmt.Fprintf(out, "\nType %q to connect and verify, or press Enter to cancel: ", plan.Confirmation); err != nil {
		return err
	}
	if !in.Scan() || strings.TrimSpace(in.Text()) != plan.Confirmation {
		fmt.Fprintln(out, "Cancelled. No changes made.")
		return in.Err()
	}
	fmt.Fprintln(out, "\nVerifying selected connections...")
	report, err := plan.Apply(context.Background())
	fmt.Fprint(out, report)
	if err == nil {
		fmt.Fprintln(out, "\nNext: review and enable the server and hooks in each client, then reload. Keep machine-specific settings out of Git.")
	}
	return err
}

func choose(s *project.Setup, in *bufio.Scanner, out io.Writer, defaults string) error {
	ask := func(prompt, fallback string) (string, error) {
		fmt.Fprintf(out, "%s [%s]: ", prompt, fallback)
		if !in.Scan() {
			if err := in.Err(); err != nil {
				return "", err
			}
			return "", io.EOF
		}
		v := strings.ToLower(strings.TrimSpace(in.Text()))
		if v == "q" {
			return "", io.EOF
		}
		if v == "" {
			v = fallback
		}
		return v, nil
	}
	v, err := ask("Client names (space-separated)", defaults)
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, name := range strings.Fields(strings.ReplaceAll(v, ",", " ")) {
		selected[name] = true
	}
	for i := range s.Choices {
		c := &s.Choices[i]
		c.Selected = selected[c.Name]
		delete(selected, c.Name)
	}
	if len(selected) > 0 {
		return errors.New("unknown client; enter names from the list")
	}
	for i := range s.Choices {
		c := &s.Choices[i]
		if !c.Selected {
			continue
		}
		if c.Global() {
			current, err := s.GlobalAccess(c.Name)
			if err != nil {
				return err
			}
			c.Existing = current
			fallback := "read"
			if current == project.ReviewOnly {
				fallback = "review"
			}
			identity := c.Name
			if identity == "desktop" {
				identity = "claude"
			}
			mode, err := ask(c.Label+" — read only (read) or draft as "+identity+" for your approval (review)", fallback)
			if err != nil {
				return err
			}
			switch mode {
			case "read":
				c.Access = project.Reader
			case "review":
				c.Access = project.ReviewOnly
			default:
				return errors.New("expected read or review for global connections")
			}
			continue
		}
		if c.Conflict() {
			return fmt.Errorf("%s: review conflicting settings first; run whisper doctor", c.Label)
		}
		if !c.Configured() {
			mode, err := ask(c.Label+" — review drafts before sharing (review), read only (read), or allow direct publishing (write)", "review")
			if err != nil {
				return err
			}
			switch mode {
			case "read":
				c.Access = project.Reader
			case "review":
				c.Access = project.ReviewOnly
			case "write":
				c.Access = project.Writer
			default:
				return errors.New("expected review, read or write")
			}
		}
		if !c.HasHooks {
			continue
		}
		mode := "off"
		if c.Receive {
			mode = "receive"
		}
		if c.Auto {
			mode = "auto"
		}
		prompt := c.Label + " — updates on " + s.ThreadFor(c.Name) + ": off, receive"
		if c.Access == project.Writer {
			prompt += ", or auto (receive and publish marked summaries without review)"
		}
		mode, err = ask(prompt, mode)
		if err != nil {
			return err
		}
		switch mode {
		case "off", "receive", "auto":
			c.Receive = mode != "off"
			c.Auto = mode == "auto"
		default:
			return errors.New("invalid update mode")
		}
	}
	return nil
}
