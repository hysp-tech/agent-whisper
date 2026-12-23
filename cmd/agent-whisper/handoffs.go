package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func runHandoffs(p project.Project, f whisper.HandoffQuery) error {
	b, err := project.ReadBinding(p.Space)
	if err != nil {
		return err
	}
	f.Thread = b.ViewThread(f.Thread)
	s, err := whisper.Open(p.Space, "local", true)
	if err != nil {
		return err
	}
	defer s.Close()
	for {
		page, err := s.Handoffs(context.Background(), f)
		if err != nil {
			return err
		}
		if f.Before == 0 {
			fmt.Printf("HANDOFFS  /  %s  ·  reported status, not proof of work\n", page.Thread)
			if len(page.Handoffs) == 0 {
				fmt.Println("  No matching targeted handoffs.")
			}
		}
		writeHandoffs(os.Stdout, page.Handoffs)
		if page.NextBefore == 0 {
			return nil
		}
		f.Before = page.NextBefore
	}
}

func writeHandoffs(out io.Writer, handoffs []whisper.Handoff) {
	for _, h := range handoffs {
		fmt.Fprintf(out, "  r%-5d  %-22s  %s", h.Rev, route(h.Agent, h.To), display(h.Status, 16))
		if h.UpdatedRev != h.Rev {
			fmt.Fprintf(out, " at r%d", h.UpdatedRev)
		}
		fmt.Fprintln(out)
	}
}

func kindLabel(kind string, rev int64, status string) string {
	if kind == "ack" {
		return fmt.Sprintf("ack r%d: %s", rev, display(status, 16))
	}
	return display(kind, 16)
}
