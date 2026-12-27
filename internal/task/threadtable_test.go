package task_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// parks is ParkAfter passing, then the sweep as the machine runs it: only on a task it is due for.
func parks(r *reviewRig) { r.sweepAfter(domain.ParkAfter) }

// idlesLong is a day passing with no message, then the sweep.
func idlesLong(r *reviewRig) { r.sweepAfter(domain.IdleEnd) }

func (r *reviewRig) sweepAfter(d time.Duration) {
	r.h.advance(d)
	if r.h.get(r.id).Due(r.h.clock.Now()) {
		r.take(r.h.svc.TimeLimit(r.h.ctx(), r.id))
	}
}

// slotBack is the machine giving a task that wants its slot one again.
func slotBack(r *reviewRig) {
	if r.h.get(r.id).WantsSlot() {
		r.report(task.Report{Kind: task.SlotBack})
	}
}

// hearsMidTurn is a person's line while the agent works, which the runner holds until the turn ends.
func hearsMidTurn(r *reviewRig) {
	said := line("mei", "also the footer")
	said.Held = domain.HeldScreen
	r.take(r.h.svc.Hear(r.h.ctx(), r.id, said))
}

// lineOut is the runner typing the held line.
func lineOut(r *reviewRig) {
	r.report(task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseLineOut, "line-also the footer")})
}

// threadTable is what a person does in a chat thread, on a task with no review prompt.
var threadTable = []struct {
	name  string
	steps []reviewStep
}{
	{"20 publishes mid-turn", seq(runs, pubs("d1"))},
	{"21 publishes mid-turn, turn ends", seq(runs, pubs("d1"), heard(1))},
	{"22 turn ends with nothing published", seq(runs, heard(1))},
	{"23 idle, a message, turn ends", seq(runs, pubs("d1"), heard(1), keptReopen, heard(2))},
	{"24 idle for ten minutes", seq(runs, pubs("d1"), heard(1), parks)},
	{"25 parked, a message, slot back", seq(runs, pubs("d1"), heard(1), parks, keptReopen, slotBack)},
	{"26 parked, woken, turn ends", seq(runs, pubs("d1"), heard(1), parks, keptReopen, slotBack, heard(2))},
	{"27 idle for a day", seq(runs, pubs("d1"), heard(1), parks, idlesLong)},
	{"28 idle for a day, a message", seq(runs, pubs("d1"), heard(1), parks, idlesLong, keptReopen)},
	{"29 ended by a person while idle", seq(runs, pubs("d1"), heard(1), personEnds)},
	{"30 asks a person, answered, turn ends", seq(runs, asks, heard(1))},
	{"31 session exits while idle", seq(runs, pubs("d1"), heard(1), exits)},
	{"32 turn ends with an error", seq(runs, endsWith(1, "rate limit"))},
	{"33 a line mid-turn: turn end, line out, working", seq(runs, hearsMidTurn, heard(1), lineOut, works)},
	{"34 a line mid-turn: working, turn end, line out", seq(runs, hearsMidTurn, works, heard(1), lineOut)},
	{"35 a line mid-turn: line out, working, turn end", seq(runs, hearsMidTurn, lineOut, works, heard(1))},
	{"36 a line mid-turn, then the next turn ends", seq(runs, hearsMidTurn, heard(1), lineOut, works, pubs("d2"), heard(2))},
	{"37 a line mid-turn, ten minutes after the next turn", seq(runs, hearsMidTurn, heard(1), lineOut, works, heard(2), parks)},
	{"38 idle, an old working line heard again", seq(runs, pubs("d1"), heard(1), works, parks)},
}

func driveThread(t *testing.T, flow domain.Flow, s []reviewStep) string {
	t.Helper()
	h := newHarness(t)
	r := &reviewRig{h: h, id: h.start(flow, "")}
	for _, step := range s {
		step(r)
		if got := h.get(r.id); got.Idle() && !got.HoldsNoSlot() && got.IdleUntil.IsZero() {
			t.Errorf("an idle task holds its slot with no park time: %+v", got)
		}
	}
	return r.line() + " awaits=" + string(h.get(r.id).Awaits)
}

// threadRow is one row of the table: a case on one flow, its line on develop's rules and on these.
type threadRow struct{ name, flow, develop, now string }

// developLine is the line of wantReviewTable that starts with key, which develop's rules printed.
func developLine(key string) string {
	for _, l := range strings.Split(wantReviewTable, "\n") {
		if rest, ok := strings.CutPrefix(l, key); ok {
			return rest
		}
	}
	return ""
}

// threadRows runs every row of the review table, and every case of the thread table on a plain and a threaded task. A
// task a chat thread started ran the plain flow on develop, so its develop line is the plain one.
func threadRows(t *testing.T) []threadRow {
	t.Helper()
	var rows []threadRow
	for _, c := range reviewTable {
		var plain string
		for _, flow := range c.flows {
			key := fmt.Sprintf("%-50s %-16s ", c.name, flow)
			now := driveReview(t, flow, c.steps)
			if flow == domain.Plain {
				plain = now
			}
			rows = append(rows, threadRow{c.name, flow.String(), developLine(key), now})
		}
		if plain == "" {
			plain = driveReview(t, domain.Plain, c.steps)
		}
		rows = append(rows, threadRow{c.name, domain.Threaded.String(), plain, driveReview(t, domain.Threaded, c.steps)})
	}
	for _, c := range threadTable {
		plain := driveThread(t, domain.Plain, c.steps)
		rows = append(rows, threadRow{c.name, domain.Plain.String(), plain, plain})
		rows = append(rows, threadRow{c.name, domain.Threaded.String(), plain, driveThread(t, domain.Threaded, c.steps)})
	}
	return rows
}

// TestOnlyAThreadsRowsDifferFromDevelop prints every row whose line on these rules differs from its line on develop's,
// with the count of rows. Every such row must be a threaded task's.
func TestOnlyAThreadsRowsDifferFromDevelop(t *testing.T) {
	rows := threadRows(t)
	differ := differing(t, rows)
	out := fmt.Sprintf("%d rows, %d differ\n%s\n", len(rows), len(differ), strings.Join(differ, "\n"))
	if path := os.Getenv("THREAD_TABLE_OUT"); path != "" {
		if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out != wantThreadTable {
		t.Errorf("the thread table:\n%s", out)
	}
	if !slices.ContainsFunc(rows, func(r threadRow) bool { return r.flow == domain.Threaded.String() && r.develop != r.now }) {
		t.Error("no threaded row differs from develop")
	}
}

// differing prints each row whose line differs from develop's, and fails the test on one that is not a threaded task's.
func differing(t *testing.T, rows []threadRow) []string {
	t.Helper()
	var out []string
	for _, r := range rows {
		if r.develop == r.now {
			continue
		}
		out = append(out, fmt.Sprintf("%-40s %-6s develop: %s\n%-47s now:     %s", r.name, r.flow, r.develop, "", r.now))
		if r.flow != domain.Threaded.String() {
			t.Errorf("row %q on %s differs from develop:\ndevelop %s\nnow     %s", r.name, r.flow, r.develop, r.now)
		}
	}
	return out
}

const wantThreadTable = `160 rows, 45 differ
01 review turn ends, no new version      thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
01b review turn ends with the old number thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
02 review turn publishes v2              thread develop: done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=1 path=starting>running,running>running,running>waiting
03 review turn ends with an error        thread develop: done reason="agent stopped after the first version: rate limit" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="agent stopped after the first version: rate limit" delivers=[] typed=1 path=starting>running,running>running
03b first turn ends with an error        thread develop: done reason="agent stopped after the first version: rate limit" delivers=[] typed=0 path=starting>running,running>done
                                                now:     running reason="agent stopped after the first version: rate limit" delivers=[] typed=1 path=starting>running,running>running
04 first turn heard twice before the review thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
05 review turn end heard twice           thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
05b review turn end heard by three services thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
07 reopened in its session, turn ends    thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running,running>running
07b reopened on a second run, turn ends  thread develop: running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
                                                now:     error task person-1: transition refused: no keep window has ended on a running task
08 reopened, review end heard again      thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running
08b reopened, review end heard again, turn ends thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running,running>running
09 reopened, publishes v2                thread develop: done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=1 path=starting>running,running>running,running>running,running>waiting
10 done on exit, reopened, turn ends     thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running,running>running
10b done on exit, reopened, turn 1 heard again thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running,running>running
10c done on exit, reopened, publishes v2 thread develop: done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=1 path=starting>running,running>running,running>running,running>waiting
10e done on exit, reopened on a second run, turn ends thread develop: running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
                                                now:     error task person-1: transition refused: no keep window has ended on a running task
10d done on an error, reopened, turn ends thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>running,running>running
11 idle done, reopened, publishes v1     thread develop: running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
                                                now:     error task person-1: transition refused: published on waiting in a thread task
11b same, then review turn ends          thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
                                                now:     error task person-1: transition refused: published on waiting in a thread task
12b failed with v1 before its turn ended, reopened thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>running
13b same, then review turn ends          thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>running
15 session exits while v1 waits          thread develop: done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done
                                                now:     running reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>running
15b session exits on a reopened task     thread develop: done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
                                                now:     running reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>running,running>running
15c session exits on a task reopened after an exit thread develop: done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
                                                now:     running reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>running,running>running
17 asks a person while v1 waits          thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>running
18 asks a person in its review turn      thread develop: done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
                                                now:     running reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>running
20 publishes mid-turn                    thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     running reason="published version 1" delivers=[] typed=0 path=starting>running,running>running awaits=
21 publishes mid-turn, turn ends         thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>running,running>waiting awaits=idle
22 turn ends with nothing published      thread develop: running reason="started" delivers=[] typed=0 path=starting>running awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>waiting awaits=idle
23 idle, a message, turn ends            thread develop: done reason="answered in the session; no new version" delivers=[] typed=0 path=starting>running,running>done,done>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>running,running>waiting awaits=idle
24 idle for ten minutes                  thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>running,running>waiting awaits=idle-parked
25 parked, a message, slot back          thread develop: running reason="someone else typed" delivers=[] typed=0 path=starting>running,running>done,done>running awaits=
                                                now:     running reason="woken by a message, and its machine has a slot for it again" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>running awaits=
26 parked, woken, turn ends              thread develop: done reason="answered in the session; no new version" delivers=[] typed=0 path=starting>running,running>done,done>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>running,running>waiting awaits=idle
27 idle for a day                        thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     done reason="idle for 24 hours with no message" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>done awaits=
28 idle for a day, a message             thread develop: error task person-1: transition refused: keep window ended awaits=
                                                now:     running reason="someone else typed" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>done,done>running awaits=
29 ended by a person while idle          thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     done reason="ended by person" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>done awaits=
30 asks a person, answered, turn ends    thread develop: running reason="answered by mia" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running,running>waiting awaits=idle
31 session exits while idle              thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     failed reason="session ended after version 1" delivers=[] typed=0 path=starting>running,running>running,running>waiting,waiting>failed awaits=
33 a line mid-turn: turn end, line out, working thread develop: running reason="started" delivers=[] typed=0 path=starting>running awaits=
                                                now:     running reason="a message woke it" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running awaits=
34 a line mid-turn: working, turn end, line out thread develop: running reason="started" delivers=[] typed=0 path=starting>running awaits=
                                                now:     running reason="a message woke it" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running awaits=
35 a line mid-turn: line out, working, turn end thread develop: running reason="started" delivers=[] typed=0 path=starting>running awaits=
                                                now:     running reason="a message woke it" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running awaits=
36 a line mid-turn, then the next turn ends thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running,running>running,running>waiting awaits=idle
37 a line mid-turn, ten minutes after the next turn thread develop: running reason="started" delivers=[] typed=0 path=starting>running awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>waiting,waiting>running,running>waiting awaits=idle-parked
38 idle, an old working line heard again thread develop: done reason="published version 1" delivers=[] typed=0 path=starting>running,running>done awaits=
                                                now:     waiting reason="turn ended, idle until a message" delivers=[] typed=0 path=starting>running,running>running,running>waiting awaits=idle-parked
`
