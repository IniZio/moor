package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunPageShowsWhereItsMachineRestartedAndTheAgentWasRevived(t *testing.T) {
	s := new(script)
	s.add(sec(1), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "working on it", Source: domain.SourceTranscript})
	s.note(sec(2), domain.PhaseRevived, domain.RevivedWords("claude", true))
	th := threadWith(domain.Task{State: domain.Running, Harness: "claude"}, nil, s.rows, nil, "")
	var lines []string
	for _, it := range flat(th.Items) {
		if it.Kind == itemMoor {
			lines = append(lines, it.Line)
		}
	}
	if len(lines) != 1 || lines[0] != "Its machine restarted; the agent's session was resumed; its turn was cut" {
		t.Errorf("moor's lines on the page = %q", lines)
	}
}

func flat(items []threadItem) []threadItem {
	var out []threadItem
	for _, it := range items {
		out = append(out, it)
		out = append(out, flat(it.Nested)...)
	}
	return out
}
