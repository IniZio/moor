package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// Every policy a held Box's proxy is served must carry a settings and spec version above the one before it, or the
// proxy keeps the one before: free, then taken by a task at any version, then that task ended, then given back.
func TestAHeldBoxsSpecVersionRisesAtEveryClaimEndAndGiveBack(t *testing.T) {
	const step = 1 << 20
	free := func(holds int64) domain.Box { return domain.Box{Holds: holds} }
	taken := func(holds int64) domain.Box { return domain.Box{Holds: holds, Task: "41"} }
	cases := []struct {
		name  string
		b     domain.Box
		spec  int
		works bool
		want  int
	}{
		{"never taken", free(0), 0, false, 0},
		{"taken by a task with no spec", taken(1), 0, true, step},
		{"taken by a task at spec 3", taken(1), 3, true, step + 3},
		{"a spec past the room it has", taken(1), 5 * step, true, 2*step - 2},
		{"its task ended, not given back", taken(1), 3, false, 2*step - 1},
		{"given back, at the Box's own version 41", free(2), 41, false, 2*step + 41},
		{"taken again", taken(3), 0, true, 3 * step},
	}
	prev := -1
	for _, c := range cases {
		got := c.b.HeldVersion(c.spec, c.works)
		if got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
		if c.name != "a spec past the room it has" && got <= prev {
			t.Errorf("%s: %d does not rise above %d", c.name, got, prev)
		}
		prev = got
	}
}
