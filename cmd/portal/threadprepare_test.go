package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type buildCall struct {
	repo  domain.Repo
	by    domain.Person
	asked domain.TaskID
}

// buildFake is the warm service the Apply queues a Prepare through: it keeps each call and answers q and err.
type buildFake struct {
	mu    sync.Mutex
	calls []buildCall
	q     domain.BuildQueued
	err   error
}

func (f *buildFake) build(_ context.Context, repo domain.Repo, by domain.Person, asked domain.TaskID, _ int64) (domain.BuildQueued, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, buildCall{repo, by, asked})
	return f.q, f.err
}

func (f *buildFake) called() []buildCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]buildCall(nil), f.calls...)
}

// preparingRig is a setup rig whose Apply queues its Prepare through a fake that answers one machine, engine-03.
func preparingRig(t *testing.T) (*linkRig, *buildFake) {
	t.Helper()
	r := newSetupRig(t)
	f := &buildFake{q: domain.BuildQueued{Queued: []string{"engine-03"}}}
	r.ak.build = f.build
	return r, f
}

func pushSight(at time.Time, repos ...domain.Repo) domain.Sight {
	var access []domain.RepoAccess
	for _, repo := range repos {
		access = append(access, domain.RepoAccess{Repo: repo, Push: true})
	}
	return domain.SightOf(domain.Reach{Repos: access, FetchedAt: at}, "GitHub", time.Now())
}

// proposedSetup proposes a new setup line of shop-web from the thread and gives the open ask.
func (r *linkRig) proposedSetup(t *testing.T, line string) domain.Ask {
	t.Helper()
	if text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits(line)); isErr {
		t.Fatalf("propose: %q", text)
	}
	return r.openOf(t)[0]
}

// Apply of the thread's setup line queues one Prepare of the repository as the person who applied it, for the thread, and
// the answer says so in one more sentence.
func TestApplyingAThreadsSetupLineQueuesOnePrepareAsTheApplyingPerson(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	before := r.settingsOf(t, shopWeb)
	ask := r.proposedSetup(t, "make setup test")
	got, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", pushSight(time.Now(), shopWeb))
	if err != nil {
		t.Fatal(err)
	}
	want := []buildCall{{shopWeb, "Mia", r.id}}
	if calls := f.called(); len(calls) != 1 || calls[0] != want[0] {
		t.Errorf("builds %+v, want exactly %+v", calls, want)
	}
	if r.settingsOf(t, shopWeb).N != before.N+1 || !strings.HasPrefix(got.Decision, "Applied: v") || !strings.HasSuffix(got.Decision, " Preparing on engine-03.") {
		t.Errorf("settings v%d, the answer %q, want the setup saved and one more sentence that preparing started", r.settingsOf(t, shopWeb).N, got.Decision)
	}
	t.Logf("the agent is typed: %q", got.Decision)
}

// An Apply whose setup line a run before it saved already, as after a restart between the save and the queue, saves
// nothing and so queues no second Prepare, and its answer says how to start one.
func TestAnApplyThatSavesNothingNewQueuesNoPrepare(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	ask := r.proposedSetup(t, "make setup test")
	ctx := context.Background()
	if _, err := r.ak.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: shopWeb, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: "saved before", By: "Mia"}}); err != nil {
		t.Fatal(err)
	}
	got, err := r.ak.Answer(ctx, r.id, ask.ID, "Apply", "Mia", pushSight(time.Now(), shopWeb))
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.called(); len(calls) != 0 || !strings.HasPrefix(got.Decision, "Applied: v") || !strings.HasSuffix(got.Decision, " Preparing was not started by this Apply: the setup line was saved before it, so use Prepare now on the repository's page.") {
		t.Errorf("builds %+v, the answer %q, want no Prepare queued and the answer of a save that says how to start one", calls, got.Decision)
	}
}

// A person whose sight misses the repository is refused as before: nothing saved, nothing queued.
func TestApplyOfASetupLineByAPersonWithNoSightQueuesNothing(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	before := r.settingsOf(t, shopWeb)
	ask := r.proposedSetup(t, "make setup test")
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", toolsOnly())
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "shop-web is not among the repositories you reach") {
		t.Errorf("Apply: %v, want refused for sight", err)
	}
	if calls := f.called(); len(calls) != 0 || r.settingsOf(t, shopWeb).N != before.N || r.askNow(t, ask.ID).Answered {
		t.Errorf("builds %+v, settings v%d, ask %+v, want nothing queued, saved or answered", calls, r.settingsOf(t, shopWeb).N, r.askNow(t, ask.ID))
	}
}

// notQueued is a Prepare that cannot be queued: what the build answers and the sight of who applies, whether the build is
// called at all, and the words the answer must hold.
type notQueued struct {
	name  string
	err   error
	sight domain.Sight
	calls int
	why   string
}

// wantDone checks that Apply saved the setup line though the Prepare was not queued, and said why in one sentence.
func (c notQueued) wantDone(t *testing.T) {
	t.Helper()
	r, f := preparingRig(t)
	f.err = c.err
	before := r.settingsOf(t, shopWeb)
	ask := r.proposedSetup(t, "make setup test")
	got, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", c.sight)
	if err != nil {
		t.Fatalf("Apply: %v, want it done", err)
	}
	if after := r.settingsOf(t, shopWeb); after.N != before.N+1 || after.Text != ask.Spec.Text {
		t.Errorf("settings v%d, want the setup line saved as v%d", after.N, before.N+1)
	}
	words := !strings.HasPrefix(got.Decision, "Applied: v") || !strings.Contains(got.Decision, "Preparing did not start") || !strings.Contains(got.Decision, c.why) || strings.Contains(got.Decision, "\n")
	if calls := f.called(); len(calls) != c.calls || words {
		t.Errorf("%d builds, the answer %q, want the setup saved and one sentence with %q", len(calls), got.Decision, c.why)
	}
	t.Logf("the agent is typed: %q", got.Decision)
}

// A Prepare that cannot be queued leaves the Apply done: the setup line is saved and the answer says why preparing did not
// start, in one sentence of the words the Prepare now button uses.
func TestAPrepareThatCannotBeQueuedLeavesTheApplyDoneAndSaysWhy(t *testing.T) {
	t.Parallel()
	now := time.Now()
	fresh := pushSight(now, shopWeb)
	for _, c := range []notQueued{
		{"no machine", domain.ErrNoMachineAlive, fresh, 1, "Preparing did not start: No machine is online to build on."},
		{"not allowed", domain.ErrNotAllowed, fresh, 1, "Preparing did not start: "},
		{"no setup line", domain.ErrNoSetupLine, fresh, 1, "has no setup command"},
		{"a fault", errors.New("the store is down"), fresh, 1, "Preparing did not start: moor could not queue it"},
		{"the forge has not answered", nil, pushSight(now.Add(-2*time.Hour), shopWeb), 0, "Preparing did not start: GitHub has not answered since"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.wantDone(t)
		})
	}
}

// A task's own repo_spec Apply is what it was: no Prepare is queued, and its answer says nothing of one.
func TestARepositoryTasksOwnRepoSpecApplyQueuesNoPrepare(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	r.startOwn("90")
	text, isErr := r.propose("90", map[string]any{"why": "Set the build up", "target": "repo_spec", "edits": setupEdits("make x")})
	if isErr {
		t.Fatalf("propose: %q", text)
	}
	var ask domain.Ask
	for _, a := range must(r.store().Asks(context.Background(), "90")) {
		ask = a
	}
	got, err := r.ak.Answer(context.Background(), "90", ask.ID, "Apply", "Mia", domain.Sight{})
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.called(); len(calls) != 0 || !strings.HasPrefix(got.Decision, "Applied: v") || strings.Contains(got.Decision, "Prepar") {
		t.Errorf("builds %+v, the answer %q, want no Prepare and the answer as before", calls, got.Decision)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// lineTaker is the session of the thread's agent: it takes each line and keeps it, and counts the steers that wake it.
type lineTaker struct {
	mu     sync.Mutex
	lines  []string
	steers int
}

func (l *lineTaker) Steer(context.Context, domain.TaskID) (task.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.steers++
	return task.Outcome{}, nil
}

func (l *lineTaker) PersonWantsSlot(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

func (l *lineTaker) Reopen(context.Context, domain.TaskID, domain.MessageData) (task.Outcome, error) {
	return task.Outcome{}, domain.ErrRefused
}

func (l *lineTaker) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (l *lineTaker) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, text)
	return "", nil
}

func (l *lineTaker) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	return l.Type(ctx, id, text, line)
}

func (l *lineTaker) typed() ([]string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...), l.steers
}

// preparedFor stores a Prepare task of shop-web that asked marks, as the warm service starts one, and gives it as stored.
func (r *linkRig) preparedFor(t *testing.T, asked domain.TaskID) domain.Task {
	t.Helper()
	ctx := context.Background()
	svc, db := r.tasks()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mark := domain.Prepare{Machine: "build-1", Key: "k-" + string(id), Setup: "make setup", Asked: asked, Apply: 9}
	if _, err := svc.StartPrepare(ctx, domain.PrepareStart{ID: id, Repo: shopWeb, Commit: "c1", By: "Mia", Prompt: "Prepare it", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	got, err := db.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// hearing is the hook that tells the thread, over a session that takes the lines typed to it. The answers the rig's own
// Apply left due are typed first, as the answer route types them, so what the session holds is the end alone.
func (r *linkRig) hearing(t *testing.T, taker *lineTaker) prepareEnds {
	t.Helper()
	talk := conversation.New(conversation.Deps{Tasks: r.store(), Act: taker, Lines: taker, Asks: r.ak, Keyboard: &conversation.Keyboard{}})
	for _, a := range r.stored(t) {
		if a.Delivery == domain.AnswerDue {
			if _, err := talk.Deliver(context.Background(), a, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	taker.lines, taker.steers = nil, 0
	return prepareEnds{db: r.store(), deliver: talk.DeliverInTurn, publicURL: "https://moor.test/"}
}

// ends is how the warm service tells of p's Apply, of machines Prepares, failed of them failed.
func ends(p domain.Task, machines, failed int) domain.PrepareEnd {
	var thread domain.TaskID
	var apply int64
	if p.Prepare != nil {
		thread, apply = p.Prepare.Asked, p.Prepare.Apply
	}
	return domain.PrepareEnd{Thread: thread, Apply: apply, Repo: p.Repo, Task: p.ID, Machines: machines, Failed: failed}
}

// The Prepare a thread's Apply asked for keeps the thread in its mark in the store, so a deploy between the queue and the
// end loses nothing. When it ends ready the thread's agent is typed one line that wakes it as an answer does, and a
// second report of the same end types no second.
func TestAPrepareThatEndsReadyTypesTheThreadOneLineOnce(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	p := r.preparedFor(t, r.id)
	if p.Prepare == nil || p.Prepare.Asked != r.id || p.Prepare.Apply != 9 {
		t.Fatalf("the stored Prepare %+v, want it to name thread %s", p.Prepare, r.id)
	}
	taker := &lineTaker{}
	hear, kept := r.hearing(t, taker), len(r.stored(t))
	for range 2 {
		hear.ended(context.Background(), ends(p, 1, 0))
	}
	lines, steers := taker.typed()
	want := "Prepare of " + shopWeb.String() + " ended: ready (https://moor.test/tasks/" + string(p.ID) + ")"
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "moor answer to ask ") || !strings.HasSuffix(lines[0], ": "+want) || steers != 1 {
		t.Errorf("typed %q after %d steers, want one line ending %q after one wake", lines, steers, want)
	}
	if n := len(r.stored(t)); n != kept+1 {
		t.Errorf("the thread keeps %d asks, want %d, the one the end was typed through added", n, kept+1)
	}
	t.Logf("the agent is typed: %q", lines)
}

// A Prepare that ends failed types the thread fixed words and the Prepare task's page, never the reason: setup's output
// and the runner's error are text the repository controls, which the page shows as data.
func TestAPrepareThatEndsFailedTypesFixedWordsAndNoReason(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	p := r.preparedFor(t, r.id)
	taker := &lineTaker{}
	r.hearing(t, taker).ended(context.Background(), ends(p, 1, 1))
	lines, _ := taker.typed()
	want := "Prepare of " + shopWeb.String() + " ended: failed (https://moor.test/tasks/" + string(p.ID) + ")"
	if len(lines) != 1 || !strings.HasSuffix(lines[0], ": "+want) || strings.Contains(lines[0], "IGNORE") || strings.Contains(lines[0], "evil.example") {
		t.Errorf("typed %q, want one line ending %q and nothing of the reason", lines, want)
	}
	t.Logf("the agent is typed: %q", lines)
}

// The Prepares of one Apply on several machines type one line that counts the failed ones and links the repository's page.
func TestThePreparesOfOneApplyOnSeveralMachinesTypeOneCountingLine(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	p := r.preparedFor(t, r.id)
	taker := &lineTaker{}
	hear := r.hearing(t, taker)
	for range 2 {
		hear.ended(context.Background(), ends(p, 3, 2))
	}
	lines, steers := taker.typed()
	want := "Prepare of " + shopWeb.String() + " ended: failed on 2 of 3 machines (https://moor.test/repositories/github.com/example-org/shop-web)"
	if len(lines) != 1 || !strings.HasSuffix(lines[0], ": "+want) || steers != 1 {
		t.Errorf("typed %q after %d steers, want one line ending %q", lines, steers, want)
	}
	t.Logf("the agent is typed: %q", lines)
}

// A Prepare no thread's Apply asked for, as the Prepare now button starts one, tells the thread nothing.
func TestAPrepareTheButtonStartedTellsNoThread(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	p := r.preparedFor(t, "")
	taker, kept := &lineTaker{}, len(r.stored(t))
	r.hearing(t, taker).ended(context.Background(), ends(p, 1, 0))
	if lines, steers := taker.typed(); len(lines) != 0 || steers != 0 || len(r.stored(t)) != kept {
		t.Errorf("typed %q after %d steers, asks %+v, want nothing", lines, steers, r.stored(t))
	}
}
