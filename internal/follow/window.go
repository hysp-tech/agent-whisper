package follow

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/hysp-tech/agent-whisper/internal/whisper"
)

// Reserve room for the binding, history warnings and checkpoint instructions.
// Keep whole entries: latest suffix for a new session, contiguous prefix for a
// returning one. Each 4096-byte entry fits even with the longest labels.
const entryBudget = 7000

func window(entries []whisper.Entry, fresh bool) []whisper.Entry {
	remaining := entryBudget
	for i := range entries {
		j := i
		if fresh {
			j = len(entries) - 1 - i
		}
		remaining -= len(formatEntry(entries[j]))
		if remaining < 0 {
			if fresh {
				return entries[j+1:]
			}
			return entries[:i]
		}
	}
	return entries
}

func formatEntry(e whisper.Entry) string {
	to := ""
	if e.Kind == "ack" {
		to = fmt.Sprintf(" for handoff r%d: %s", e.HandoffRev, e.Status)
	} else if e.To != "" {
		to = " to " + e.To
	}
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, e.Text)
	return fmt.Sprintf("- r%d %s (%s%s): %s\n", e.Rev, e.Agent, e.Kind, to, text)
}
