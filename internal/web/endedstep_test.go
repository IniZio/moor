package web

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAStepOfAFailedTaskEndsNoLaterThanTheTask(t *testing.T) {
	s := started(&script{id: "145"}).note(sec(10), domain.PhaseStarted, "").note(sec(20), domain.PhaseBox, "").note(sec(25), domain.PhaseDesk, "build-1")
	s.state(min2(102, 0), domain.Starting, domain.Failed, "desk container exited with code 137")
	v := buildRun(taskIn("145", domain.Failed), s.rows, start.Add(13*time.Hour))
	for _, st := range partOf(t, v, "setup").Steps {
		if strings.HasPrefix(st.Name, "Check out") && st.Dur != "1h 41m" {
			t.Errorf("the checkout step lasted %q, want 1h 41m: from the desk until the task failed", st.Dur)
		}
	}
}
