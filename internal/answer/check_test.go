package answer_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// checkRun is a check as the fake forge keeps it.
type checkRun struct {
	id     string
	target domain.CheckTarget
	check  domain.Check
}

// forgeChecks keeps check runs in a list, like a forge, and finds one again by its external id. Deny fails every call.
type forgeChecks struct {
	mu    sync.Mutex
	runs  []*checkRun
	deny  error
	calls int
}

func (k *forgeChecks) CheckTarget(ev domain.Event) (domain.CheckTarget, bool) {
	return domain.CheckTarget{Repo: "acme/app", Rev: ev.Rev}, true
}

func (k *forgeChecks) CheckWriter(context.Context) (answer.CheckWriter, error) { return k, nil }

func (k *forgeChecks) FindCheck(_ context.Context, t domain.CheckTarget, c domain.Check) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls++
	if k.deny != nil {
		return "", false, k.deny
	}
	for _, r := range k.runs {
		if r.target == t && r.check.Name == c.Name && r.check.ExternalID == c.ExternalID {
			return r.id, true, nil
		}
	}
	return "", false, nil
}

func (k *forgeChecks) CreateCheck(_ context.Context, t domain.CheckTarget, c domain.Check) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls++
	if k.deny != nil {
		return k.deny
	}
	k.runs = append(k.runs, &checkRun{id: "k" + strconv.Itoa(len(k.runs)+1), target: t, check: c})
	return nil
}

func (k *forgeChecks) UpdateCheck(_ context.Context, _ domain.CheckTarget, id string, c domain.Check) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls++
	if k.deny != nil {
		return k.deny
	}
	for _, r := range k.runs {
		if r.id == id {
			r.check = c
		}
	}
	return nil
}

// only is the one check run the forge holds.
func (k *forgeChecks) only(t *testing.T) *checkRun {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.runs) != 1 {
		t.Fatalf("%d check runs, want 1", len(k.runs))
	}
	return k.runs[0]
}

func noteText(row domain.EventRow) string {
	var n domain.NoteData
	_ = json.Unmarshal(row.Data, &n)
	return n.Text
}

type checkRig struct {
	*rig
	checks *forgeChecks
}

func newCheckRig(t *testing.T) *checkRig {
	t.Helper()
	r := newRig(t)
	cr := &checkRig{rig: r, checks: &forgeChecks{}}
	r.svc = cr.replica()
	r.tasks.NotifyFailed(func(ctx context.Context, tk domain.Task, from domain.State) { _ = r.svc.Failed(ctx, tk, from) })
	return cr
}

// replica is another portal process on the same database and the same forge.
func (cr *checkRig) replica() *answer.Service {
	return answer.New(answer.Deps{
		Tasks: cr.tasks, Reads: cr.mem, Deliveries: cr.rows, Posters: map[domain.EventSource]answer.Poster{"forge": cr.poster},
		Checkers: map[domain.EventSource]answer.Checker{"forge": cr.checks}, PublicURL: "https://portal.example.test",
		Clock: tasktest.NewClock(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)),
	})
}

// queued starts a task of spec for the pull request, as the webhook does, and says its start to the service.
func (cr *checkRig) queued(spec string, by domain.Person) domain.TaskID {
	cr.t.Helper()
	cr.n++
	id := domain.TaskID("c" + strconv.Itoa(cr.n))
	_, err := cr.tasks.StartByEvent(context.Background(), task.EventInput{
		ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: domain.SpecName(spec), File: "tasks/" + spec + ".yaml"},
		Event: domain.Event{Source: "forge", Group: "acme/app#7", Rev: "abc1234def"}, Prompt: "p", By: by,
	})
	if err != nil {
		cr.t.Fatal(err)
	}
	cr.svc.Effects(context.Background(), []task.Effect{{Kind: task.Started, Task: id}})
	return id
}

func (cr *checkRig) start(id domain.TaskID) {
	cr.t.Helper()
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := cr.tasks.Report(context.Background(), id, rep); err != nil {
			cr.t.Fatal(err)
		}
	}
}

func TestAnEventTaskGetsAnInProgressCheckOnTheHeadCommitWhenItStarts(t *testing.T) {
	cr := newCheckRig(t)
	id := cr.queued("evidence", "")
	got := cr.checks.only(t)
	want := domain.Check{Name: "moor / evidence", ExternalID: string(id), RunURL: "https://portal.example.test/tasks/" + string(id)}
	if got.check != want || got.target != (domain.CheckTarget{Repo: "acme/app", Rev: "abc1234def"}) {
		t.Errorf("check %+v on %+v, want %+v", got.check, got.target, want)
	}
}

func TestThePublishedVerdictEndsTheCheckAndItsFirstWordSetsTheConclusion(t *testing.T) {
	for _, c := range []struct {
		line  string
		want  domain.CheckConclusion
		title string
	}{
		{"pass: 8 passed", domain.CheckSuccess, "8 passed"},
		{"fail: 1 regression, 6 passed", domain.CheckNeutral, "1 regression, 6 passed"},
		{"blocked: app did not start", domain.CheckNeutral, "app did not start"},
		{"Five of five flows passed.", domain.CheckNeutral, "Five of five flows passed."},
	} {
		t.Run(c.line, func(t *testing.T) {
			cr := newCheckRig(t)
			id := cr.queued("evidence", "")
			cr.start(id)
			if err := cr.publish(id, "d1", c.line); err != nil {
				t.Fatal(err)
			}
			got := cr.checks.only(t).check
			if !got.Finished || got.Conclusion != c.want || got.Title != c.title || got.ResultURL != "https://results.example/d1" || got.RunURL == "" {
				t.Errorf("check %+v, want %s titled %q on the result page", got, c.want, c.title)
			}
		})
	}
}

func TestATaskThatEndedWithNoResultEndsItsCheckNeutralWithTheReason(t *testing.T) {
	cr := newCheckRig(t)
	id := cr.queued("evidence", "")
	cr.start(id)
	if _, err := cr.tasks.MachineRevoked(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	got := cr.checks.only(t).check
	if !got.Finished || got.Conclusion != domain.CheckNeutral || got.Title != "machine revoked" || got.ResultURL != "" || got.RunURL == "" {
		t.Errorf("check %+v", got)
	}
}

func TestANewerPushEndsTheOlderTasksCheckSkippedAndNamesTheNewCommit(t *testing.T) {
	cr := newCheckRig(t)
	old := cr.queued("evidence", "")
	cr.start(old)
	out, err := cr.tasks.StartByEvent(context.Background(), task.EventInput{
		ID: "newer", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "evidence", File: "tasks/evidence.yaml"},
		Event: domain.Event{Source: "forge", Group: "acme/app#7", Rev: "fedcba9876"}, Prompt: "p", CancelInProgress: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cr.svc.Effects(context.Background(), out.Effects)
	got := cr.checks.only(t).check
	if !got.Finished || got.Conclusion != domain.CheckSkipped || got.Title != "Superseded by fedcba9" || got.ExternalID != string(old) {
		t.Errorf("check %+v", got)
	}
}

func TestAForbiddenCheckLeavesTheCommentAndTheTaskAloneAndIsRecordedOnce(t *testing.T) {
	cr := newCheckRig(t)
	cr.checks.deny = errors.New("403 Resource not accessible by integration")
	id := cr.queued("evidence", "")
	cr.start(id)
	if err := cr.publish(id, "d1", "pass: 8 passed"); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if cr.state(id) != domain.Done || len(cr.poster.comments) != 1 {
		t.Errorf("state %s, %d comments", cr.state(id), len(cr.poster.comments))
	}
	if cr.checks.calls != 2 {
		t.Errorf("%d check calls, want one for the start and one for the publish, none repeated", cr.checks.calls)
	}
	notes := 0
	for _, row := range cr.mem.Events(id) {
		if p, _ := domain.NotePhase(noteText(row)); row.Kind == domain.KindNote && p == domain.PhaseCheckFailed {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("%d notes of the failed check, want 1", notes)
	}
}

func TestASecondReplicaThatFinishesTheTaskUpdatesTheSameCheck(t *testing.T) {
	cr := newCheckRig(t)
	id := cr.queued("evidence", "")
	cr.start(id)
	other := cr.replica()
	if _, err := other.Publish(context.Background(), id, task.PublishInput{Line: "pass: 3 passed", EntryURL: "https://results.example/d1", Digest: "d1"}); err != nil {
		t.Fatal(err)
	}
	got := cr.checks.only(t).check
	if !got.Finished || got.Conclusion != domain.CheckSuccess {
		t.Errorf("check %+v", got)
	}
}

func TestATaskAPersonStartedGetsNoCheck(t *testing.T) {
	cr := newCheckRig(t)
	id := cr.queued("evidence", "Mia")
	cr.start(id)
	if err := cr.publish(id, "d1", "pass: 8 passed"); err != nil {
		t.Fatal(err)
	}
	if cr.checks.calls != 0 {
		t.Errorf("%d check calls for a task a person started", cr.checks.calls)
	}
}
