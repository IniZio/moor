package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/task"
)

func TestALimitShowsItsResetAsAClockTimeTheSameUTCDayAndWithTheDateOtherwise(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 22, 30, 0, 0, time.UTC)
	at := now.Add(-time.Minute)
	for until, want := range map[time.Time]string{
		now.Add(time.Hour):     "api.anthropic.com reached its usage limit at 22:29 UTC. It resets at 23:30 UTC.",
		now.Add(2 * time.Hour): "api.anthropic.com reached its usage limit at 22:29 UTC. It resets at Dec 6, 00:30 UTC.",
		now.Add(-time.Hour):    "api.anthropic.com reached its usage limit at 22:29 UTC. It was to reset at 21:30 UTC; the wait ends at the agent's next answer from it.",
		{}:                     "api.anthropic.com reached its usage limit.",
	} {
		if got := limitView(task.Limit{Host: "api.anthropic.com", Until: until}, at, now).More; got != want {
			t.Errorf("until %v: %q, want %q", until, got, want)
		}
	}
}
