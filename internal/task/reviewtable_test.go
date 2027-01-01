package task_test

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// reviewRig drives one task with a review prompt through the task service, as a machine and a bridge would: after each
// turn's end it claims the review turn, and it posts each delivery owed.
type reviewRig struct {
	h       *harness
	id      domain.TaskID
	typed   int
	deliver []int
	err     error
	// turns is the newest turn end heard, which the agent's working line carries as the runner's does.
	turns int64
}

type reviewStep func(*reviewRig)

func (r *reviewRig) take(out task.Outcome, err error) {
	if err != nil {
		if r.err == nil {
			r.err = err
		}
		return
	}
	for _, fx := range out.Effects {
		if fx.Kind == task.Deliver {
			r.deliver = append(r.deliver, fx.Version)
			r.take(r.h.svc.Delivered(r.h.ctx(), r.id, task.DeliveredInput{Target: "pr", ExternalID: "c1", Version: fx.Version}))
		}
	}
}

func (r *reviewRig) report(rep task.Report) { r.take(r.h.report(r.id, rep)) }

// tick claims the review turn as the machine does, and counts the prompt typed when it is owed.
func (r *reviewRig) tick() {
	out, err := r.h.svc.ReviewTurn(r.h.ctx(), r.id)
	for _, fx := range out.Effects {
		if fx.Kind == task.SendReviewTurn {
			r.typed++
		}
	}
	r.take(out, err)
}

func runs(r *reviewRig) {
	r.turns = 0
	r.report(task.Report{Kind: task.SlotTaken})
	r.report(task.Report{Kind: task.PartsUp})
}

func pubs(digest string) reviewStep {
	return func(r *reviewRig) {
		r.take(r.h.svc.Publish(r.h.ctx(), r.id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/" + digest, Digest: digest}))
	}
}

// ends is turn number turn's end, after which the machine claims the review turn, as it does between turns.
func ends(turn int64) reviewStep {
	return func(r *reviewRig) { r.heard(turn); r.tick() }
}

// heard is turn number turn's end with no machine tick after it.
func heard(turn int64) reviewStep {
	return func(r *reviewRig) { r.heard(turn) }
}

func (r *reviewRig) heard(turn int64) {
	r.turns = max(r.turns, turn)
	r.report(task.Report{Kind: task.TurnEnded, Turn: turn})
}

func endsWith(turn int64, text string) reviewStep {
	return func(r *reviewRig) {
		r.turns = max(r.turns, turn)
		r.report(task.Report{Kind: task.TurnEnded, Turn: turn, Text: text})
		r.tick()
	}
}

func works(r *reviewRig) { r.report(task.Report{Kind: task.Working, Turn: r.turns}) }

func exits(r *reviewRig) { r.report(task.Report{Kind: task.HarnessExited}) }

func lost(r *reviewRig) { r.report(task.Report{Kind: task.PartLost, Text: "desk exited"}) }

func ticks(r *reviewRig) { r.tick() }

// olderNoted is the note an older portal wrote for turn number turn's end, which moved nothing.
func olderNoted(turn int64) reviewStep {
	return func(r *reviewRig) {
		r.report(task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseTurn, fmt.Sprint(turn))})
	}
}

func keptReopen(r *reviewRig) {
	r.take(r.h.svc.Steer(r.h.ctx(), r.id))
	works(r)
}

func runReopen(r *reviewRig) {
	r.h.advance(cfg.KeepWindow)
	r.take(r.h.svc.Released(r.h.ctx(), r.id))
	r.take(r.h.svc.Reopen(r.h.ctx(), r.id, line("mia", "also add a test")))
	runs(r)
}

func idles(r *reviewRig) {
	r.h.advance(domain.IdleDone)
	r.take(r.h.svc.TimeLimit(r.h.ctx(), r.id))
}

func reviewFails(r *reviewRig) {
	r.tick()
	r.take(r.h.svc.ReviewFailed(r.h.ctx(), r.id, "the session is gone"))
}

func personEnds(r *reviewRig) { r.take(r.h.svc.End(r.h.ctx(), r.id)) }

func asks(r *reviewRig) {
	r.take(r.h.svc.Asked(r.h.ctx(), r.id))
	r.take(r.h.svc.Answered(r.h.ctx(), r.id, "mia", 0))
}

// together is turn number turn's end heard by 24 services at once.
func together(turn int64) reviewStep {
	return func(r *reviewRig) {
		run := r.h.get(r.id).Run
		r.turns = max(r.turns, turn)
		heard := make(chan task.Outcome, 24)
		var wg sync.WaitGroup
		for range 24 {
			wg.Go(func() { heard <- r.hearOn(task.New(r.h.mem, r.h.clock, cfg), run, turn) })
		}
		wg.Wait()
		close(heard)
		for out := range heard {
			r.take(out, nil)
		}
	}
}

// hearOn is turn number turn's end heard by svc, with nothing owed when svc refuses it.
func (r *reviewRig) hearOn(svc *task.Service, run, turn int64) task.Outcome {
	out, err := svc.Report(r.h.ctx(), r.id, task.Report{Kind: task.TurnEnded, Run: run, Runner: "r1", Turn: turn})
	if err != nil {
		return task.Outcome{}
	}
	return out
}

func seq(s ...reviewStep) []reviewStep { return s }

// firstRun is a first run whose first turn published version 1 and ended, after which the review prompt went in and the
// agent started its review turn.
var firstRun = seq(runs, pubs("d1"), ends(1), works)

func then(head []reviewStep, s ...reviewStep) []reviewStep {
	return append(append([]reviewStep{}, head...), s...)
}

var (
	reviewed    = then(firstRun, ends(2))
	exited      = seq(runs, pubs("d1"), ends(1), exits)
	allFlows    = []domain.Flow{domain.Plain, domain.Evented, domain.Answering}
	plainOnly   = []domain.Flow{domain.Plain}
	reviewTable = []struct {
		name  string
		flows []domain.Flow
		steps []reviewStep
	}{
		{"01 review turn ends, no new version", allFlows, reviewed},
		{"01b review turn ends with the old number", allFlows, then(firstRun, ends(1))},
		{"01c first turn end heard again before review turn", allFlows, seq(runs, pubs("d1"), ends(1), heard(1))},
		{"02 review turn publishes v2", allFlows, then(firstRun, pubs("d2"), ends(2))},
		{"03 review turn ends with an error", allFlows, then(firstRun, endsWith(2, "rate limit"))},
		{"03b first turn ends with an error", allFlows, seq(runs, pubs("d1"), endsWith(1, "rate limit"))},
		{"04 first turn heard twice before the review", allFlows, seq(runs, pubs("d1"), heard(1), heard(1), ticks, works, ends(2))},
		{"05 review turn end heard twice", allFlows, then(reviewed, ends(2))},
		{"05b review turn end heard by three services", allFlows, then(firstRun, together(2))},
		{"06 older portal noted the review end, heard again", allFlows, then(firstRun, olderNoted(2), ends(2))},
		{"07 reopened in its session, turn ends", allFlows, then(reviewed, keptReopen, ends(3))},
		{"07b reopened on a second run, turn ends", allFlows, then(reviewed, runReopen, ends(1))},
		{"08 reopened, review end heard again", allFlows, then(reviewed, keptReopen, ends(2))},
		{"08b reopened, review end heard again, turn ends", allFlows, then(reviewed, keptReopen, ends(2), ends(3))},
		{"09 reopened, publishes v2", allFlows, then(reviewed, keptReopen, pubs("d2"), ends(3))},
		{"10 done on exit, reopened, turn ends", allFlows, then(exited, keptReopen, ends(2))},
		{"10b done on exit, reopened, turn 1 heard again", allFlows, then(exited, keptReopen, ends(1), ends(2))},
		{"10c done on exit, reopened, publishes v2", allFlows, then(exited, keptReopen, pubs("d2"), ends(2))},
		{"10e done on exit, reopened on a second run, turn ends", allFlows, then(exited, runReopen, ends(1))},
		{"10d done on an error, reopened, turn ends", allFlows, then(firstRun, endsWith(2, "rate limit"), keptReopen, ends(3))},
		{"11 idle done, reopened, publishes v1", plainOnly, seq(runs, ends(1), idles, keptReopen, pubs("d1"), ends(2))},
		{"11b same, then review turn ends", plainOnly, seq(runs, ends(1), idles, keptReopen, pubs("d1"), ends(2), works, ends(3))},
		{"12 review not typed, failed, reopened", allFlows, seq(runs, pubs("d1"), heard(1), reviewFails, runReopen, ends(1), works, ends(2))},
		{"12b failed with v1 before its turn ended, reopened", allFlows, seq(runs, pubs("d1"), lost, runReopen, ends(1), works, ends(2))},
		{"13 failed with no version, reopened, publishes v1", allFlows, seq(runs, lost, runReopen, pubs("d1"), ends(1))},
		{"13b same, then review turn ends", allFlows, seq(runs, lost, runReopen, pubs("d1"), ends(1), works, ends(2))},
		{"14 ended by a person in its review turn, reopened", plainOnly, then(firstRun, personEnds, keptReopen, ends(3))},
		{"15 session exits while v1 waits", allFlows, seq(runs, pubs("d1"), ends(1), exits)},
		{"15b session exits on a reopened task", allFlows, then(reviewed, keptReopen, exits)},
		{"15c session exits on a task reopened after an exit", allFlows, then(exited, keptReopen, exits)},
		{"17 asks a person while v1 waits", allFlows, seq(runs, pubs("d1"), asks, ends(1), works, ends(2))},
		{"18 asks a person in its review turn", allFlows, then(firstRun, asks, ends(2))},
	}
)

// tryFlow stands for a task a Try measures, which an event starts and which answers nothing.
const tryFlow = domain.Flow(99)

func (h *harness) reviewTask(flow domain.Flow) domain.TaskID {
	if flow != tryFlow {
		return h.start(flow, "check it")
	}
	id := h.id("try")
	in := h.evInFrom(id, source, "acme/app#try", "rev-1")
	in.ArmRun, in.ReviewPrompt = id, "check it"
	h.ok(h.svc.StartByEvent(h.ctx(), in))
	return id
}

func (r *reviewRig) line() string {
	if r.err != nil {
		return "error " + r.err.Error()
	}
	path := strings.Join(states(r.h, r.id)[2:], ",")
	return fmt.Sprintf("%s reason=%q delivers=%v typed=%d path=%s", r.h.get(r.id).State, lastState(r.h, r.id).Reason, r.deliver, r.typed, path)
}

func driveReview(t *testing.T, flow domain.Flow, s []reviewStep) string {
	t.Helper()
	h := newHarness(t)
	r := &reviewRig{h: h, id: h.reviewTask(flow)}
	for _, step := range s {
		step(r)
	}
	return r.line()
}

// TestTheReviewTable drives each case through the task service and prints one line per case and flow: the final state,
// the newest state row's reason, the versions delivered, how often the review prompt was typed and the state rows.
func TestTheReviewTable(t *testing.T) {
	var got []string
	for _, c := range reviewTable {
		for _, flow := range c.flows {
			got = append(got, fmt.Sprintf("%-50s %-16s %s", c.name, flow, driveReview(t, flow, c.steps)))
		}
	}
	got = append(got, fmt.Sprintf("%-50s %-16s %s", "16 a Try's task, review turn ends", "try", driveReview(t, tryFlow, reviewed)))
	out := strings.Join(got, "\n") + "\n"
	if path := os.Getenv("REVIEW_TABLE_OUT"); path != "" {
		if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out != wantReviewTable {
		t.Error(tableMismatch("the review table", "wantReviewTable", "REVIEW_TABLE_OUT", wantReviewTable, out))
	}
}

const wantReviewTable = `01 review turn ends, no new version                plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
01 review turn ends, no new version                event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
01 review turn ends, no new version                event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
01b review turn ends with the old number           plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
01b review turn ends with the old number           event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
01b review turn ends with the old number           event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
01c first turn end heard again before review turn  plain            running reason="started" delivers=[] typed=1 path=starting>running
01c first turn end heard again before review turn  event            running reason="started" delivers=[] typed=1 path=starting>running
01c first turn end heard again before review turn  event answering  running reason="started" delivers=[] typed=1 path=starting>running
02 review turn publishes v2                        plain            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>running,running>done
02 review turn publishes v2                        event            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>running,running>done
02 review turn publishes v2                        event answering  done reason="delivered version 2" delivers=[2] typed=1 path=starting>running,running>delivering,delivering>done
03 review turn ends with an error                  plain            done reason="agent stopped after the first version: rate limit" delivers=[] typed=1 path=starting>running,running>done
03 review turn ends with an error                  event            done reason="agent stopped after the first version: rate limit" delivers=[] typed=1 path=starting>running,running>done
03 review turn ends with an error                  event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
03b first turn ends with an error                  plain            done reason="agent stopped after the first version: rate limit" delivers=[] typed=0 path=starting>running,running>done
03b first turn ends with an error                  event            done reason="agent stopped after the first version: rate limit" delivers=[] typed=0 path=starting>running,running>done
03b first turn ends with an error                  event answering  done reason="delivered version 1" delivers=[1] typed=0 path=starting>running,running>delivering,delivering>done
04 first turn heard twice before the review        plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
04 first turn heard twice before the review        event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
04 first turn heard twice before the review        event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
05 review turn end heard twice                     plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
05 review turn end heard twice                     event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
05 review turn end heard twice                     event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
05b review turn end heard by three services        plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
05b review turn end heard by three services        event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
05b review turn end heard by three services        event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
06 older portal noted the review end, heard again  plain            running reason="started" delivers=[] typed=1 path=starting>running
06 older portal noted the review end, heard again  event            running reason="started" delivers=[] typed=1 path=starting>running
06 older portal noted the review end, heard again  event answering  running reason="started" delivers=[] typed=1 path=starting>running
07 reopened in its session, turn ends              plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
07 reopened in its session, turn ends              event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
07 reopened in its session, turn ends              event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
07b reopened on a second run, turn ends            plain            running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
07b reopened on a second run, turn ends            event            running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
07b reopened on a second run, turn ends            event answering  running reason="started" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>queued,queued>starting,starting>running
08 reopened, review end heard again                plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
08 reopened, review end heard again                event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
08 reopened, review end heard again                event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
08b reopened, review end heard again, turn ends    plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
08b reopened, review end heard again, turn ends    event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
08b reopened, review end heard again, turn ends    event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
09 reopened, publishes v2                          plain            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>running,running>done
09 reopened, publishes v2                          event            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>running,running>done
09 reopened, publishes v2                          event answering  done reason="delivered version 2" delivers=[1 2] typed=1 path=starting>running,running>delivering,delivering>done,done>running,running>delivering,delivering>done
10 done on exit, reopened, turn ends               plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10 done on exit, reopened, turn ends               event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10 done on exit, reopened, turn ends               event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
10b done on exit, reopened, turn 1 heard again     plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10b done on exit, reopened, turn 1 heard again     event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10b done on exit, reopened, turn 1 heard again     event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
10c done on exit, reopened, publishes v2           plain            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>running,running>done
10c done on exit, reopened, publishes v2           event            done reason="published version 2" delivers=[] typed=1 path=starting>running,running>done,done>running,running>running,running>done
10c done on exit, reopened, publishes v2           event answering  done reason="delivered version 2" delivers=[1 2] typed=1 path=starting>running,running>delivering,delivering>done,done>running,running>delivering,delivering>done
10e done on exit, reopened on a second run, turn ends plain            running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
10e done on exit, reopened on a second run, turn ends event            running reason="started" delivers=[] typed=1 path=starting>running,running>done,done>queued,queued>starting,starting>running
10e done on exit, reopened on a second run, turn ends event answering  running reason="started" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>queued,queued>starting,starting>running
10d done on an error, reopened, turn ends          plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10d done on an error, reopened, turn ends          event            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
10d done on an error, reopened, turn ends          event answering  running reason="someone else typed" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done,done>running
11 idle done, reopened, publishes v1               plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
11b same, then review turn ends                    plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
12 review not typed, failed, reopened              plain            running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
12 review not typed, failed, reopened              event            running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
12 review not typed, failed, reopened              event answering  running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
12b failed with v1 before its turn ended, reopened plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
12b failed with v1 before its turn ended, reopened event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
12b failed with v1 before its turn ended, reopened event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>delivering,delivering>done
13 failed with no version, reopened, publishes v1  plain            running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
13 failed with no version, reopened, publishes v1  event            running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
13 failed with no version, reopened, publishes v1  event answering  running reason="started" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running
13b same, then review turn ends                    plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
13b same, then review turn ends                    event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>done
13b same, then review turn ends                    event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>failed,failed>queued,queued>starting,starting>running,running>delivering,delivering>done
14 ended by a person in its review turn, reopened  plain            running reason="someone else typed" delivers=[] typed=1 path=starting>running,running>done,done>running
15 session exits while v1 waits                    plain            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done
15 session exits while v1 waits                    event            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done
15 session exits while v1 waits                    event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>delivering,delivering>done
15b session exits on a reopened task               plain            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
15b session exits on a reopened task               event            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
15b session exits on a reopened task               event answering  done reason="delivered version 1" delivers=[1 1] typed=1 path=starting>running,running>delivering,delivering>done,done>running,running>delivering,delivering>done
15c session exits on a task reopened after an exit plain            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
15c session exits on a task reopened after an exit event            done reason="session ended after the first version" delivers=[] typed=1 path=starting>running,running>done,done>running,running>done
15c session exits on a task reopened after an exit event answering  done reason="delivered version 1" delivers=[1 1] typed=1 path=starting>running,running>delivering,delivering>done,done>running,running>delivering,delivering>done
17 asks a person while v1 waits                    plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
17 asks a person while v1 waits                    event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
17 asks a person while v1 waits                    event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>waiting,waiting>running,running>delivering,delivering>done
18 asks a person in its review turn                plain            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
18 asks a person in its review turn                event            done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>waiting,waiting>running,running>done
18 asks a person in its review turn                event answering  done reason="delivered version 1" delivers=[1] typed=1 path=starting>running,running>waiting,waiting>running,running>delivering,delivering>done
16 a Try's task, review turn ends                  try              done reason="reviewed in the session; no new version" delivers=[] typed=1 path=starting>running,running>done
`
