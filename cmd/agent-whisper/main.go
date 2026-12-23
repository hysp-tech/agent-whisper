package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/hysp-tech/agent-whisper/internal/desktop"
	"github.com/hysp-tech/agent-whisper/internal/follow"
	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	args := desktop.AppArgs(os.Args[1:])
	hook := len(args) > 0 && args[0] == "hook"
	if len(args) > 0 && !hook && !strings.HasPrefix(args[0], "-") {
		if err := runProject(args); err != nil {
			log.Fatal(err)
		}
		return
	}
	name := filepath.Base(os.Args[0])
	if hook {
		name += " hook"
		args = args[1:]
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: %s [flags]\n", name)
		fs.PrintDefaults()
		if !hook {
			fmt.Fprintln(fs.Output(), "\n"+projectUsage+"\n\nRun agent-whisper hook -help for manual hook options.")
		}
	}
	var cfg follow.Config
	var readOnly, reviewOnly bool
	fs.StringVar(&cfg.Space, "space", "", "absolute path to a private shared context directory (required)")
	fs.StringVar(&cfg.Agent, "agent", "", "author label for this client, e.g. codex (required)")
	if hook {
		fs.StringVar(&cfg.Thread, "thread", "", "thread to follow (required unless using -follow)")
		fs.BoolVar(&cfg.Managed, "follow", false, "use the active project binding and its sharing policy")
		fs.BoolVar(&cfg.Checkpoints, "checkpoints", false, "allow marked one-line checkpoints on Stop; enable on both events")
	} else {
		fs.BoolVar(&readOnly, "read-only", false, "open an existing space without publishing")
		fs.BoolVar(&reviewOnly, "review-only", false, "allow proposals instead of direct publishing")
	}
	fs.Parse(args)
	if fs.NArg() != 0 {
		log.Fatal("unexpected arguments; see -help")
	}
	ctx := context.Background()
	if hook {
		if cfg.Managed {
			if cfg.Thread != "" || cfg.Checkpoints || !filepath.IsAbs(cfg.Space) || (cfg.Agent != "claude" && cfg.Agent != "codex") {
				log.Fatal("-follow requires an absolute -space and -agent claude or codex; cannot combine with -thread or -checkpoints")
			}
			binding, err := project.ReadBinding(cfg.Space)
			if err != nil {
				log.Fatal(err)
			}
			cfg.Thread = binding.ThreadFor(cfg.Agent)
			cfg.Checkpoints, cfg.Pickup = binding.HookPermissions(cfg.Space, cfg.Agent)
			if cfg.Thread == "" {
				fmt.Println("{}")
				return
			}
		}
		if err := follow.Run(ctx, cfg, os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if readOnly && reviewOnly {
		log.Fatal("choose either -read-only or -review-only")
	}
	s, err := whisper.Open(cfg.Space, cfg.Agent, readOnly)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	srv := s.Server(reviewOnly)
	if !readOnly {
		access := project.Writer
		if reviewOnly {
			access = project.ReviewOnly
		}
		srv.AddReceivingMiddleware(project.ObserveCalls(cfg.Space, cfg.Agent, access))
	}
	if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
