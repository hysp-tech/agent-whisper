package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/hysp-tech/ghostplex/internal/desktop"
	"github.com/hysp-tech/ghostplex/internal/project"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

const projectUsage = `Project commands (run setup or init at the root):
  ghostplex setup [-dry-run]                       Choose clients, preview changes and verify connections
  ghostplex migrate [-apply] CLIENT              Preview or migrate an Agent Whisper connection
  ghostplex init                                   Create a private local space
  ghostplex connect [-dry-run] [-read-only|-review-only] CLIENT
                                                 Add project MCP config for claude, codex, cursor or gemini
  ghostplex review [ID]                            List pending drafts or review one in the terminal
  ghostplex desktop [THREAD|.]                     Assign work, track handoffs and review drafts (macOS)
  ghostplex watch [-once] [-preview] [THREAD|.]    Monitor agents, entries, handoffs and reviews
  ghostplex handoffs [-to AGENT] [-status STATE] [THREAD|.]
                                                 List targeted handoffs and their reported status
  ghostplex follow [-dry-run] [THREAD|.]           Set Claude Code and Codex to incoming only (. = main)
  ghostplex pickup CLIENT on|off                   Notify claude or codex of queue metadata across threads
  ghostplex unfollow                               Pause all managed hooks; leave MCP connected
  ghostplex probe CLIENT                           Test the next managed prompt in claude or codex
  ghostplex doctor                                 Test project MCP tools and check prompt hook activity
  ghostplex status                                 Show configuration and observed prompt checks`

func runProject(args []string) error {
	name := args[0]
	fs := flag.NewFlagSet("ghostplex "+name, flag.ExitOnError)
	fs.Usage = func() { fmt.Fprintln(fs.Output(), projectUsage); fs.PrintDefaults() }
	var apply, readOnly, reviewOnly, preview, once, showText bool
	var minArgs, maxArgs int
	var query sac.HandoffQuery
	switch name {
	case "migrate":
		minArgs, maxArgs = 1, 1
		fs.BoolVar(&apply, "apply", false, "rewrite only this managed connection and its matching hooks")
	case "setup":
		fs.BoolVar(&preview, "dry-run", false, "preview recommended settings without writing or launching servers")
	case "review", "desktop":
		maxArgs = 1
	case "handoffs":
		fs.StringVar(&query.To, "to", "", "filter by recipient label")
		fs.StringVar(&query.Status, "status", "", "filter by pending, accepted, declined or completed")
		maxArgs = 1
	case "watch":
		fs.BoolVar(&once, "once", false, "print one plain-text snapshot and exit")
		fs.BoolVar(&showText, "preview", false, "include short excerpts of published entries (never draft bodies)")
		maxArgs = 1
	case "probe":
		minArgs, maxArgs = 1, 1
	case "pickup":
		minArgs, maxArgs = 2, 2
	case "connect":
		fs.BoolVar(&readOnly, "read-only", false, "omit proposal and publish tools")
		fs.BoolVar(&reviewOnly, "review-only", false, "allow proposals instead of direct publishing")
		minArgs = 1
		fallthrough
	case "follow":
		fs.BoolVar(&preview, "dry-run", false, "show target files without writing changes")
		maxArgs = 1
	case "init", "status", "doctor", "unfollow":
	default:
		return fmt.Errorf("unknown command %q; see -help", name)
	}
	fs.Parse(args[1:])
	if fs.NArg() < minArgs || fs.NArg() > maxArgs {
		return errors.New(projectUsage)
	}
	if name == "setup" {
		return runSetup(preview)
	}
	if name == "desktop" {
		p, err := desktop.OpenProject()
		if err != nil {
			return err
		}
		return desktop.Run(p, fs.Arg(0))
	}
	p, err := project.Locate(name == "init")
	if err != nil {
		return err
	}
	switch name {
	case "migrate":
		report, err := p.Migrate(fs.Arg(0), apply)
		fmt.Print(report)
		return err
	case "handoffs":
		query.Thread = fs.Arg(0)
		return runHandoffs(p, query)
	case "watch":
		return runWatch(p, fs.Arg(0), once, showText)
	case "review":
		return runReview(p, fs.Arg(0))
	case "pickup":
		if fs.Arg(1) != "on" && fs.Arg(1) != "off" {
			return errors.New("usage: ghostplex pickup <claude|codex> on|off")
		}
		if err := p.SetPickup(fs.Arg(0), fs.Arg(1) == "on"); err != nil {
			return err
		}
		fmt.Printf("%s queue pickup %s (cross-thread metadata on prompt submission). No execution or publishing permissions changed.\n", fs.Arg(0), fs.Arg(1))
	case "probe":
		code, err := p.Probe(fs.Arg(0))
		if err != nil {
			return err
		}
		fmt.Printf("Expected code: %s (next %s prompt in this project, within 5 minutes).\n", code, fs.Arg(0))
		fmt.Println(`Without pasting the code, ask: "Without using any tools, what GhostPlex probe code came with this prompt? Reply with the code or NONE."`)
		fmt.Println("Compare the answer here, then run ghostplex status. Nothing was published.")
	case "doctor":
		report, err := p.Doctor(context.Background())
		fmt.Print(report)
		return err
	case "init", "status":
		fmt.Printf("Project: %s\nSpace: %s\n", p.Root, p.Space)
		if name == "init" {
			fmt.Println("Ready. Next: ghostplex connect [-dry-run] <claude|codex|cursor|gemini>")
			return nil
		}
		status, err := p.Status()
		if err != nil {
			return err
		}
		fmt.Print(status)
	case "connect":
		access := project.Writer
		switch {
		case readOnly && reviewOnly:
			return errors.New("choose either -read-only or -review-only")
		case readOnly:
			access = project.Reader
		case reviewOnly:
			access = project.ReviewOnly
		}
		msg, err := p.Connect(fs.Arg(0), access, preview)
		if err != nil {
			return err
		}
		fmt.Println(msg)
	case "follow":
		thread := fs.Arg(0)
		if fs.NArg() == 0 || thread == "." {
			thread = "main"
		}
		paths, err := p.Follow(thread, preview)
		if err != nil {
			return err
		}
		action := "Following"
		if preview {
			action = "Would follow"
		}
		fmt.Printf("%s %s (incoming only) via:\n  %s\n", action, thread, strings.Join(paths, "\n  "))
		fmt.Println("Follow resets queue pickup and automatic checkpoints to off.")
		if !preview {
			fmt.Println("Review and enable the prompt hooks in your clients.")
		}
	case "unfollow":
		if err := p.Unfollow(); err != nil {
			return err
		}
		fmt.Println("Follow off. Managed hooks are idle; MCP configuration is unchanged.")
	}
	return nil
}
