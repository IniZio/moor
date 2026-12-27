package web

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A person's task_wait on a thread's task that idles answers at once with the task as task_read gives it, whether the
// task still holds its slot or parked: nothing moves the task again until someone writes to it.
func TestTaskWaitAnswersAtOnceOnAnIdleThreadsTask(t *testing.T) {
	for _, awaits := range []domain.Awaits{domain.AwaitsIdle, domain.AwaitsIdleParked} {
		g, srv, reads := waitRig(t, awaits, func(c *Config, _ *Deps) { c.BoxWait = time.Minute })
		answer := startWait(t, srv, map[string]any{"task": "11"})
		stillWaiting(t, reads, answer, 3)
		g.setState("11", domain.Waiting)
		if text := waitAnswer(t, answer); !strings.HasPrefix(text, "task 11 waiting\n") {
			t.Errorf("%s: %q, want the idle task read at once", awaits, text)
		}
	}
}
