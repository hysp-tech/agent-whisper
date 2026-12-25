package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/hysp-tech/ghostplex/internal/localdb"
	"github.com/hysp-tech/ghostplex/internal/sac"
)

const pythonModules = "math, statistics, decimal, fractions, random, datetime, itertools, functools, collections, re, json, csv"

type pythonResult struct {
	State, Output string
	MS            int64
}

type pythonJob struct {
	token, thread string
	cancel        context.CancelFunc
	done          chan pythonResult
}

// Accept only a complete, top-level Python fence present in this saved reply.
// Don't try to reinterpret nested Markdown, accept an arbitrary script from the
// renderer, or execute text that the source viewer would visually escape.
var pythonFence = regexp.MustCompile("(?im)^(```|~~~)(?:python3?|py)[ \\t]*\\n")

func pythonBlock(answer, source string) bool {
	if strings.TrimSpace(source) == "" || len(source) > 32<<10 || strings.IndexFunc(source, func(r rune) bool {
		return unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && r != '\n' && r != '\t')
	}) >= 0 {
		return false
	}
	answer = strings.ReplaceAll(answer, "\r\n", "\n")
	needle := source + "\n"
	for _, m := range pythonFence.FindAllStringSubmatchIndex(answer, -1) {
		marker := answer[m[2]:m[3]]
		rest, ok := strings.CutPrefix(answer[m[1]:], needle)
		if !ok {
			continue
		}
		end, _, _ := strings.Cut(rest, "\n")
		if strings.TrimRight(end, " \t") == marker && !strings.Contains("\n"+source, "\n"+marker) {
			return true
		}
	}
	return false
}

// Only the explicit Run button reaches this bridge action. No worker is
// launched on a Send, preview, poll, or change of tools. Keep results out of
// snapshots, prompts and debug reports: the user may copy them into a draft.
func (s *session) pythonRequest(ctx context.Context, r request) (any, error) {
	if r.Action != "startPython" {
		j := s.python
		if j == nil || j.thread != r.Thread || j.token != r.Token {
			return nil, errors.New("Python run expired")
		}
		if r.Action == "cancelPython" {
			j.cancel()
			return nil, nil
		}
		select {
		case result := <-j.done:
			s.python = nil
			return result, nil
		default:
			return nil, nil
		}
	}
	if s.python != nil {
		return nil, errors.New("a Python run is already open")
	}
	a := r.Revision
	if a == nil || a.Language != "python" || !sac.ValidLabel(r.Thread) || r.ReadProject || !r.Tools.Python {
		return nil, errors.New("enable Python in Tools and select a Python block")
	}
	path := pythonPath()
	if path == "" {
		return nil, errors.New("local Python sandbox unavailable")
	}
	db, err := localdb.Open(s.project.Space, chatFile, false)
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			db.Close()
		}
	}()
	if err := a.validate(ctx, db, r.Thread); err != nil {
		return nil, err
	}
	var answer string
	if err := db.QueryRowContext(ctx, `SELECT answer FROM turns WHERE id=? AND thread=? AND state='completed'`, a.Turn, r.Thread).Scan(&answer); err != nil || !pythonBlock(answer, a.Source) {
		return nil, errors.New("use a complete, unindented python fence up to 32 KiB without hidden characters")
	}
	p, _, err := policies(ctx, db, r.Thread)
	if err != nil || p != r.Tools {
		return nil, toolsChanged
	}
	lock, err := claim(filepath.Join(s.project.Space, "python.lock"))
	if err != nil {
		return nil, errors.New("Python is busy in another window")
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	j := &pythonJob{rand.Text(), r.Thread, cancel, make(chan pythonResult, 1)}
	s.python = j
	started = true
	go func(ref artifactRevision) {
		defer cancel()
		start := time.Now()
		result := runPython(runCtx, path, ref.Source)
		result.MS = time.Since(start).Milliseconds()
		recordActivity(db, ref.Turn, toolEvent{Kind: "python-" + result.State, MS: result.MS, Block: ref.Block})
		db.Close()
		lock.Close()
		j.done <- result
	}(*a)
	return j.token, nil
}
