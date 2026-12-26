package main

import (
	"maps"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheSessionGetsTheDeskVariablesThePromptAndTheTasksLauncher(t *testing.T) {
	s := wire.TaskStart{Prompt: "fix the build", Harness: "agent-2", DeskEnv: []wire.EnvVar{{Name: "MODEL_TOKEN", Value: "moor-placeholder-model"}, {Name: "TASK_PROMPT", Value: "not this"}}}
	got := sessionEnv(s)
	want := map[string]string{"MODEL_TOKEN": "moor-placeholder-model", "TASK_PROMPT": "fix the build", "MOOR_HARNESS": "agent-2"}
	if !maps.Equal(got, want) {
		t.Fatalf("session env %v, want %v", got, want)
	}
	s.TypePrompt = true
	if p, ok := sessionEnv(s)["TASK_PROMPT"]; ok {
		t.Errorf("a session whose prompt is typed still gets TASK_PROMPT %q", p)
	}
	s.Harness = ""
	if _, ok := sessionEnv(s)["MOOR_HARNESS"]; ok {
		t.Errorf("a start naming no harness still names one, so the image's default is not taken")
	}
}

// A reopened task's harness that takes its prompt at launch gets the reopen line in its place.
func TestAReopenedTasksHarnessThatTakesItsPromptAtLaunchGetsTheReopenLine(t *testing.T) {
	s := wire.TaskStart{Prompt: "fix the build", Handover: "# The conversation so far\n"}
	if got := sessionEnv(s)["TASK_PROMPT"]; got != runner.ReopenLine {
		t.Errorf("TASK_PROMPT is %q, want the reopen line", got)
	}
}

func TestTheRunnerHasNoHarnessFlag(t *testing.T) {
	if _, err := parse([]string{"-portal", "wss://p.example/runner/link", "-id", "m1", "-key", "k", "-harness", "agent-2"}); err == nil {
		t.Error("-harness was accepted: a task carries its harness")
	}
}
