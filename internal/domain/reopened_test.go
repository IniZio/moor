package domain

import "testing"

func TestATaskIsReopenedOnceItIsQueuedOrStartingAfterARun(t *testing.T) {
	for name, c := range map[string]struct {
		state State
		run   int64
		want  bool
	}{
		"new and queued":          {Queued, 0, false},
		"starting its first run":  {Starting, 1, false},
		"running its first run":   {Running, 1, false},
		"queued after a run":      {Queued, 1, true},
		"starting its second run": {Starting, 2, true},
	} {
		if got := (Task{State: c.state, Run: c.run}).Reopened(); got != c.want {
			t.Errorf("%s: Reopened is %v, want %v", name, got, c.want)
		}
	}
}
