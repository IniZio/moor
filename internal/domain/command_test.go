package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// An idle thread whose command runs says so on its status line, and says idle again once the command ended or was lost.
func TestTheThreadLineSaysACommandRuns(t *testing.T) {
	t.Parallel()
	idle := domain.Task{State: domain.Waiting, Awaits: domain.AwaitsIdle, Run: 2}
	for _, c := range []struct {
		phase domain.CommandPhase
		run   int64
		want  string
	}{
		{domain.CommandRunning, 2, "Running a command in its Box"},
		{domain.CommandEnded, 2, "Idle: mention @moor here to continue"},
		{domain.CommandLost, 2, "Idle: mention @moor here to continue"},
		{domain.CommandRunning, 1, "Idle: mention @moor here to continue"},
	} {
		task := idle
		task.Commands = []domain.Command{{Run: c.run, Box: domain.MainBox, N: 1, Phase: c.phase}}
		if got := domain.ThreadLine(task, domain.ThreadFacts{}); got != c.want {
			t.Errorf("%s command of run %d: %q, want %q", c.phase, c.run, got, c.want)
		}
	}
	if !domain.LineChanged(idle, domain.Task{State: domain.Waiting, Awaits: domain.AwaitsIdle, Run: 2, Commands: []domain.Command{{Run: 2, Box: domain.MainBox, N: 1, Phase: domain.CommandRunning}}}) {
		t.Error("a command that starts to run does not change the status line")
	}
}
