package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/hysp-tech/agent-whisper/internal/project"
	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

func runReview(p project.Project, arg string) error {
	var id int64
	if arg != "" {
		n, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || n <= 0 {
			return errors.New("expected a positive draft ID")
		}
		id = n
	}
	ctx := context.Background()
	s, err := whisper.Open(p.Space, "local", false)
	if err != nil {
		return err
	}
	defer s.Close()
	drafts, err := s.Drafts(ctx, id)
	if err != nil {
		return err
	}
	if id == 0 {
		if len(drafts) == 0 {
			fmt.Println("No pending drafts.")
			return nil
		}
		for _, d := range drafts {
			fmt.Printf("%d  %s  %s  %s on %s at r%d\n", d.ID, d.Created, d.Agent, kindLabel(d.Kind, d.HandoffRev, d.Status), d.Thread, d.Base)
		}
		fmt.Println("Inspect a draft with: whisper review ID")
		return nil
	}
	if len(drafts) == 0 {
		return errors.New("draft not found or already resolved")
	}
	// Never accept an approval piped from a model or a script on stdin.
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("review requires an interactive terminal")
	}
	defer tty.Close()
	return review(ctx, p, s, drafts[0], tty, tty)
}

func review(ctx context.Context, p project.Project, s *whisper.Store, d whisper.Draft, in io.Reader, out io.Writer) error {
	input := bufio.NewScanner(in)
	candidate := d.Publish
	var original string
	if d.Kind == "ack" {
		e, err := s.OriginalHandoff(ctx, d)
		if err != nil {
			return err
		}
		original = fmt.Sprintf("Original handoff (%s, quoted): %q\n", route(e.Agent, e.To), e.Text)
	}
	for {
		head, err := s.Head(ctx, d.Thread)
		if err != nil {
			return err
		}
		// Quote untrusted text, including ANSI escapes, newlines and invisible controls.
		var preview strings.Builder
		fmt.Fprintf(&preview, "Draft %d from %s at %s\nProject: %q\nSpace: %q\nThread: %s (base r%d, current r%d)\nKind: %s\n", d.ID, d.Agent, d.Created, p.Root, p.Space, d.Thread, d.Base, head, d.Kind)
		if d.Kind == "ack" {
			fmt.Fprintf(&preview, "Handoff: %s r%d · Report as: %s (not permission to act)\n", d.Thread, d.HandoffRev, display(d.Status, 16))
			preview.WriteString(original)
		}
		if d.To != "" {
			fmt.Fprintf(&preview, "Handoff to: %s (not private). Publishing does not authorize execution.\n", d.To)
		}
		fmt.Fprintf(&preview, "Audience: all readers of this space. Author label: %s.\nRetention: local plaintext, no automatic expiry. Published entries are append-only.\nExact text (quoted): %q\n", d.Agent, candidate.Text)
		var confirmation string
		if head != d.Base {
			fmt.Fprintln(&preview, "Thread changed. Reconcile and propose again. Type discard or press Enter to keep the draft.")
		} else {
			confirmation = "publish " + rand.Text()[:5]
			fmt.Fprintf(&preview, "Type %q to approve this version, edit, discard, or press Enter to cancel: ", confirmation)
		}
		if _, err := io.WriteString(out, preview.String()); err != nil {
			return err
		}
		if !input.Scan() {
			return input.Err()
		}
		choice := input.Text()
		switch {
		case choice == "discard":
			if _, err := s.Resolve(ctx, d, nil); err != nil {
				return err
			}
			fmt.Fprintln(out, "Draft discarded. Nothing published.")
			return nil
		case confirmation != "" && choice == "edit":
			fmt.Fprint(out, "Replacement text (one line, not saved until approval): ")
			if !input.Scan() {
				return input.Err()
			}
			edited := candidate
			edited.Text = input.Text()
			if err := edited.Validate(); err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			candidate = edited
		case confirmation != "" && choice == confirmation:
			e, err := s.Resolve(ctx, d, &candidate.Text)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Published %s r%d as %s.\n", e.Thread, e.Rev, e.Agent)
			return nil
		default:
			fmt.Fprintln(out, "Nothing published. Original draft kept.")
			return nil
		}
	}
}
