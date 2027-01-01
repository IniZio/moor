package cli

import (
	"regexp"
	"strings"
	"testing"
)

// commandsIn reads each command a usage text names: moor and its verb, and the second word of moor box, as "moor box new".
func commandsIn(text string) []string {
	return regexp.MustCompile(`moor (?:(?:box|task) )?[a-z][a-z-]*`).FindAllString(text, -1)
}

func TestSkillPrintsEveryCommandOfTheUsageTextAndTheSSHNamesAndTheAgentTools(t *testing.T) {
	out, errText, code := run(t, boxesPortal(t, boxesJSON), "skill")
	if code != 0 || errText != "" {
		t.Fatalf("exit %d, err %q", code, errText)
	}
	commands := commandsIn(usage)
	if len(commands) < 15 {
		t.Fatalf("read only %v from the usage text", commands)
	}
	for _, c := range commands {
		if !strings.Contains(out, c) {
			t.Errorf("the manual lacks %q", c)
		}
	}
	for _, want := range []string{"ssh t<task>.moor", "ssh t<task>-<box>.moor", "ssh <name>.moor", "task_steer", "box_new", "result_read"} {
		if !strings.Contains(out, want) {
			t.Errorf("the manual lacks %q", want)
		}
	}
}

func TestSkillTakesNoArgument(t *testing.T) {
	out, _, code := run(t, boxesPortal(t, boxesJSON), "skill", "x")
	if code != 1 || out != "" {
		t.Errorf("exit %d, out %q, want 1 and nothing", code, out)
	}
}
