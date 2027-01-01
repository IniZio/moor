package machine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func (s readStore) NewestNote(ctx context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error) {
	return s.mem.NewestNote(ctx, id, phase) //nolint:wrapcheck // a test double
}

type reviveLink struct {
	*fakeLink
	rv *revivesDone
}

type revivesDone struct {
	summary bool
	now     func() time.Time
	listed  map[string]wire.Revived
}

func (l reviveLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	st, err := l.fakeLink.Open(ctx, op, body, out)
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := body.(wire.TaskStart); ok && s.Revive && err == nil {
		l.revive(s.Task, out.(*wire.TaskStartReply))
	}
	if reply, ok := out.(*wire.TaskListReply); ok && op == wire.KindTaskList {
		for i, lt := range reply.Tasks {
			if rv, ok := l.rv.listed[lt.Task]; ok {
				reply.Tasks[i].Revived = &rv
			}
		}
	}
	return st, err
}

func (l reviveLink) revive(task string, reply *wire.TaskStartReply) {
	reply.Joined = slices.Contains(l.parts[task], wire.ListedPart{Name: "desk", State: "running"})
	for i, p := range l.parts[task] {
		if p.State == "exited" && p.Name != "box" {
			l.parts[task][i] = wire.ListedPart{Name: p.Name, State: "running", RevivedAt: l.rv.now()}
		}
	}
	reply.Summary = l.rv.summary
	if !reply.Joined {
		l.rv.listed[task] = wire.Revived{At: l.rv.now(), Summary: l.rv.summary}
	}
}

func reviveRig(t *testing.T, proto int) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.proto = proto
	k.link.parts = map[string][]wire.ListedPart{}
	k.rv = &revivesDone{now: k.clock.Now, listed: map[string]wire.Revived{}}
	k.h.link = reviveLink{k.link, k.rv}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.links[k.h.id] = k.h
	return k
}

// rebooted lists every part of id as a reboot leaves it: exited now, the desk killed with code 137.
func (k *keepRig) rebooted(id domain.TaskID) {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	before := k.link.parts[string(id)]
	defer func() {
		for i, p := range k.link.parts[string(id)] {
			p.FinishedAt = k.clock.Now()
			if j := slices.IndexFunc(before, func(b wire.ListedPart) bool { return b.Name == p.Name }); j >= 0 {
				p.RevivedAt = before[j].RevivedAt
			}
			k.link.parts[string(id)][i] = p
		}
	}()
	k.link.parts[string(id)] = []wire.ListedPart{
		{Name: "box", State: "exited", ExitCode: 137},
		{Name: "boxproxy", State: "exited"},
		{Name: "desk", State: "exited", ExitCode: 137},
		{Name: "deskproxy", State: "exited"},
		{Name: "relay", State: "exited"},
	}
}

func (k *keepRig) revives(id domain.TaskID) []wire.TaskStart {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(k.link.starts), func(s wire.TaskStart) bool { return s.Task != string(id) || !s.Revive })
}

func (k *keepRig) revivedNotes(id domain.TaskID, phase string) []string {
	var out []string
	for _, r := range k.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil {
			if p, detail := domain.NotePhase(d.Text); p == phase {
				out = append(out, detail)
			}
		}
	}
	return out
}

func (k *keepRig) linesTo(id domain.TaskID, prefix string) []wire.TermSend {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(k.link.sends), func(s wire.TermSend) bool { return s.Task != string(id) || !strings.HasPrefix(s.Text, prefix) })
}

func TestATaskWhosePartsAllExitedIsRevivedWithTheSameStartAndDoesNotFail(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	got := k.load("t1")
	if got.State != domain.Running {
		t.Fatalf("the task is %s with %q, want it running", got.State, got.Failure)
	}
	starts := k.revives("t1")
	if len(starts) != 1 || starts[0].Fence != fenceOf(got) || starts[0].Handover == "" {
		t.Fatalf("revives sent = %+v, want one task.start of fence %+v with Revive and the summary", starts, fenceOf(got))
	}
	if notes := k.revivedNotes("t1", domain.PhaseRevived); len(notes) != 1 {
		t.Errorf("revived notes = %q, want one", notes)
	}
}

func TestATaskWithAPartGoneFailsAsTodayAndIsNotRevived(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.link.parts["t1"][4] = wire.ListedPart{Name: "relay", State: wire.PartMissing}
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != "the boxproxy container exited with code 0, the desk container exited with code 137, the deskproxy container exited with code 0, the relay container is gone" {
		t.Errorf("the task is %s with %q", got.State, got.Failure)
	}
	if n := len(k.revives("t1")); n != 0 {
		t.Errorf("%d revives sent, want none", n)
	}
}

func TestATaskOnARunnerBeforeReviveFailsAsToday(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive-1)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Failed || !strings.Contains(got.Failure, "the desk container exited with code 137") {
		t.Errorf("the task is %s with %q, want today's failure", got.State, got.Failure)
	}
	if n := len(k.revives("t1")); n != 0 {
		t.Errorf("%d revives sent to an old runner, want none", n)
	}
}

func TestADeskThatExitsAgainThreeMinutesAfterItsReviveFailsTheTask(t *testing.T) {
	k := reviveRig(t, wire.Proto)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	k.clock.Advance(3 * time.Minute)
	k.rebooted("t1")
	k.reconcile()
	got := k.load("t1")
	want := "the boxproxy container exited with code 0 again, the desk container exited with code 137 again, the deskproxy container exited with code 0 again, the relay container exited with code 0 again, 3 minutes after moor started them again"
	if got.State != domain.Failed || got.Failure != want {
		t.Errorf("the task is %s with %q, want failed with %q", got.State, got.Failure, want)
	}
	if n := len(k.revives("t1")); n != 1 {
		t.Errorf("%d revives sent, want the first only", n)
	}
}

// A runner before ProtoPartRevive lists no part's times, so the task is judged by its newest revived note, as before.
func TestARunnerThatListsNoPartTimesIsJudgedByItsNewestRevive(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	k.clock.Advance(3 * time.Minute)
	k.rebooted("t1")
	k.reconcile()
	got := k.load("t1")
	want := "the boxproxy container exited with code 0 again, the desk container exited with code 137 again, the deskproxy container exited with code 0 again, the relay container exited with code 0 again, 3 minutes after moor started them again"
	if got.State != domain.Failed || got.Failure != want {
		t.Errorf("the task is %s with %q, want failed with %q", got.State, got.Failure, want)
	}
	if n := len(k.revives("t1")); n != 1 {
		t.Errorf("%d revives sent, want the first only", n)
	}
}

func TestADeskThatExitsAgainElevenMinutesAfterItsReviveIsRevivedAgain(t *testing.T) {
	k := reviveRig(t, wire.Proto)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	k.clock.Advance(11 * time.Minute)
	k.rebooted("t1")
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Running {
		t.Errorf("the task is %s with %q, want running", got.State, got.Failure)
	}
	if n, notes := len(k.revives("t1")), k.revivedNotes("t1", domain.PhaseRevived); n != 2 || len(notes) != 2 {
		t.Errorf("%d revives sent and notes %q, want two of each", n, notes)
	}
}

func TestAnAgentMidTurnIsToldItsTurnWasCutUntilTheLineGoesInAndNeverAfter(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	lines := k.linesTo("t1", domain.RevivedOpening)
	want := "moor: the host restarted at 09:00 UTC and your session was resumed, which cut your turn. Every Box stopped with its files kept and its processes gone: box_start before a command, check what your last command left, then carry on."
	if len(lines) != 1 || lines[0].Text != want || !strings.HasPrefix(lines[0].ID, "revived-1-") {
		t.Fatalf("lines = %+v, want one %q", lines, want)
	}
	ctx := context.Background()
	k.h.retypeWakeLines(ctx)
	if n := len(k.linesTo("t1", domain.RevivedOpening)); n != 2 {
		t.Fatalf("%d lines after a tick with no line out note, want it typed again", n)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.Noted, Run: 1, Text: domain.NoteText(domain.PhaseLineOut, lines[0].ID)}); err != nil {
		t.Fatal(err)
	}
	k.h.retypeWakeLines(ctx)
	k.reconcile()
	if n := len(k.linesTo("t1", domain.RevivedOpening)); n != 2 {
		t.Errorf("%d lines after its line out note, want no more", n)
	}
	if got := k.load("t1"); got.State != domain.Running || got.HoldsNoSlot() {
		t.Errorf("the task is %s awaiting %q, want it running on its slot", got.State, got.Awaits)
	}
}

func TestARestingThreadGivesUpItsSlotOnItsReviveAndIsToldNothing(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.threadOn("i1")
	k.rebooted("i1")
	k.reconcile()
	k.h.retypeWakeLines(context.Background())
	got := k.load("i1")
	if got.State != domain.Waiting || !got.HoldsNoSlot() {
		t.Fatalf("the thread is %s awaiting %q, want it waiting with its slot given up", got.State, got.Awaits)
	}
	if n := len(k.revives("i1")); n != 1 {
		t.Errorf("%d revives sent, want one", n)
	}
	if len(k.link.sends) != 0 {
		t.Errorf("typed %+v to a resting thread, want nothing", k.link.sends)
	}
	if line := domain.ThreadLine(got, domain.ThreadFacts{Now: k.clock.Now()}); line != "Idle: mention @moor here to continue" {
		t.Errorf("the thread line reads %q", line)
	}
}

func TestTheReplyOfARevivalLeavesTheLockAlone(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	cur := k.load("t1")
	cur.Lock = &domain.Lock{Repos: []domain.LockRepo{{Repo: "forge.example/acme/app", Commit: "5f0e2b1"}}}
	if _, err := k.mem.Save(context.Background(), domain.TaskWrite{Task: cur}); err != nil {
		t.Fatal(err)
	}
	filled := 0
	k.h.c.cfg.FillLock = func(context.Context, domain.TaskID, domain.Started) error { filled++; return nil }
	k.rebooted("t1")
	k.reconcile()
	if n := len(k.revives("t1")); n != 1 || filled != 0 {
		t.Errorf("%d revives sent and the lock filled %d times, want one revive and the lock left as it was", n, filled)
	}
	if got := k.load("t1"); got.Lock == nil || got.Lock.CommitOf(got.Repo) != "5f0e2b1" {
		t.Errorf("the lock is %+v", got.Lock)
	}
}

func TestTheSameTickRunTwiceSendsWhatOneTickSends(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	k.reconcile()
	if n, notes, lines := len(k.revives("t1")), k.revivedNotes("t1", domain.PhaseRevived), k.linesTo("t1", domain.RevivedOpening); n != 1 || len(notes) != 1 || len(lines) != 1 {
		t.Errorf("two ticks sent %d revives, %d lines and noted %q; want what one sends", n, len(lines), notes)
	}
}

func TestAStillStartingTaskIsStartedAsTodayAndNotRevived(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"}); err != nil {
		t.Fatal(err)
	}
	k.link.held = append(k.link.held, "t1")
	k.rebooted("t1")
	k.reconcile()
	if n := len(k.revives("t1")); n != 0 || !k.link.started("t1") {
		t.Errorf("%d revives sent, started %v; want the start that resumes it, with no revive", n, k.link.started("t1"))
	}
}

func TestATaskWhoseDeadlinePassedInTheOutageIsNotRevivedAndEndsAtItsTimeLimit(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.clock.Advance(limit + time.Minute)
	k.rebooted("t1")
	k.reconcile()
	if n := len(k.revives("t1")); n != 0 {
		t.Errorf("%d revives sent to a task past its deadline", n)
	}
	k.expire()
	if got := k.load("t1"); got.State != domain.Failed || strings.Contains(got.Failure, "container") {
		t.Errorf("the task is %s with %q, want it failed at its time limit", got.State, got.Failure)
	}
}

func TestARevivalTheRunnerRefusesFailsTheTaskWithItsReasonAndNotesNoRevive(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.link.startErr = &wire.Error{Code: wire.CodeRefused, Msg: "the desk container is gone"}
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != "the desk container is gone" {
		t.Errorf("the task is %s with %q", got.State, got.Failure)
	}
	if notes := k.revivedNotes("t1", domain.PhaseRevived); len(notes) != 0 {
		t.Errorf("revived notes %q for a revive the runner refused", notes)
	}
}

// A runner that died between docker start and the session's start tells a finished session, as one that exited on resume.
func TestASessionFinishedAfterARevivalThatNeverRepliedFailsTheTask(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.link.startErr = &wire.Error{Code: wire.CodeCancelled, Msg: "link closed"}
	k.reconcile()
	k.h.line(context.Background(), wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: wire.SessionFinished})
	if got := k.load("t1"); got.State != domain.Failed || len(k.revivedNotes("t1", domain.PhaseRevived)) != 0 {
		t.Errorf("the task is %s with %q", got.State, got.Failure)
	}
}

func TestTwoReplicasThatBothReviveNoteItOnceAndTypeOneLine(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	other := &holding{c: k.h.c, id: "r1", link: k.h.link, proto: wire.ProtoRevive, log: k.h.log, starting: map[domain.TaskID]bool{}}
	t1 := k.load("t1")
	k.h.revive(context.Background(), t1)
	k.h.wg.Wait()
	other.revive(context.Background(), t1)
	other.wg.Wait()
	if n, notes := len(k.revives("t1")), k.revivedNotes("t1", domain.PhaseRevived); n != 2 || len(notes) != 1 {
		t.Errorf("%d revives sent, revived notes %q; want the runner to join two starts and one note", n, notes)
	}
	ids := map[string]bool{}
	for _, l := range k.linesTo("t1", domain.RevivedOpening) {
		ids[l.ID] = true
	}
	if len(ids) != 1 {
		t.Errorf("lines typed under ids %v, want one id the runner types once", ids)
	}
}

func TestTheRevivedNoteAndLineSayWhatTheRunnerDidNotWhichAgentItIs(t *testing.T) {
	for _, c := range []struct {
		harness string
		summary bool
		note    string
		line    string
	}{
		{"claude", true, "its host restarted; the agent started again from a written summary of this conversation; its turn was cut", "you started again from a written summary of this conversation"},
		{"grok", false, "its host restarted; the agent's session was resumed; its turn was cut", "your session was resumed"},
	} {
		t.Run(c.harness, func(t *testing.T) {
			k := reviveRig(t, wire.ProtoRevive)
			k.taskOn("t1")
			k.runsOn("t1", c.harness)
			k.rv.summary = c.summary
			k.rebooted("t1")
			k.reconcile()
			if notes := k.revivedNotes("t1", domain.PhaseRevived); len(notes) != 1 || notes[0] != c.note {
				t.Errorf("revived notes = %q, want %q", notes, c.note)
			}
			if lines := k.linesTo("t1", domain.RevivedOpening); len(lines) != 1 || !strings.Contains(lines[0].Text, c.line) {
				t.Errorf("lines = %+v, want one saying %q", lines, c.line)
			}
		})
	}
}

// Typed nothing, a resumed agent tells no new turn's end, and its task would stay running to its time limit.
func TestARevivalWhosePortalDiedBeforeItsNoteIsNotedAndToldOnTheNextTick(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.clock.Advance(time.Minute)
	k.rv.listed["t1"] = wire.Revived{At: k.clock.Now().Add(-time.Second)}
	k.reconcile()
	k.reconcile()
	if notes := k.revivedNotes("t1", domain.PhaseRevived); len(notes) != 1 || notes[0] != "its host restarted; the agent's session was resumed; its turn was cut" {
		t.Errorf("revived notes = %q, want one of the resumed session and its cut turn", notes)
	}
	if n, lines := len(k.revives("t1")), k.linesTo("t1", domain.RevivedOpening); n != 0 || len(lines) != 1 {
		t.Errorf("%d revives sent and lines %+v, want no revive and one line", n, lines)
	}
}

func TestARevivalTheRunnerListsIsNotedOnceWhicheverWayItIsHeard(t *testing.T) {
	k := reviveRig(t, wire.ProtoRevive)
	k.taskOn("t1")
	k.rebooted("t1")
	k.reconcile()
	k.clock.Advance(domain.ReviveAgainWithin + time.Hour)
	k.reconcile()
	if notes := k.revivedNotes("t1", domain.PhaseRevived); len(notes) != 1 {
		t.Errorf("revived notes = %q, want one", notes)
	}
}

func (k *keepRig) runsOn(id domain.TaskID, harness string) {
	k.t.Helper()
	cur := k.load(id)
	cur.Harness = harness
	if _, err := k.mem.Save(context.Background(), domain.TaskWrite{Task: cur}); err != nil {
		k.t.Fatal(err)
	}
}
