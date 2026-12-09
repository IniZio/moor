package answer_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
)

var (
	appRepo   = domain.Repo{Host: "forge.example", Path: "acme/app"}
	otherRepo = domain.Repo{Host: "forge.example", Path: "acme/other"}
)

// savedTasks is the list of saved tasks the service reads when it writes, which a test changes between writes.
type savedTasks struct {
	files []domain.SpecFile
	err   error
}

func (s *savedTasks) TaskSpecs(context.Context) ([]domain.SpecFile, error) { return s.files, s.err }

// onPullRequests is a saved task that starts on pull requests of repos, of any repository when it has none.
func onPullRequests(name string, repos ...domain.Repo) domain.SpecFile {
	return domain.SpecFile{File: "tasks/" + name + ".yaml", Spec: domain.TaskSpec{Name: domain.SpecName(name), On: domain.On{PullRequest: &domain.PullRequestOn{Repositories: repos}}}}
}

// staleRig is the rig whose service reads saved, and a spy on what it writes.
func staleRig(t *testing.T, saved *savedTasks) (*rig, *spy) {
	t.Helper()
	r := newRig(t)
	sp := &spy{poster: r.poster}
	r.svc = answer.New(answer.Deps{
		Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": sp},
		Clock: tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)), Specs: saved,
	})
	return r, sp
}

// publishBoth has the evidence task and then the review task publish onto one pull request's comment, and changes the
// saved tasks between the two writes with change.
func publishBoth(t *testing.T, r *rig, change func()) {
	t.Helper()
	a, b := r.running("evidence"), r.running("review")
	if err := r.publish(a, "d1", "all passed"); err != nil {
		t.Fatal(err)
	}
	change()
	if err := r.publish(b, "d2", "looks fine"); err != nil {
		t.Fatal(err)
	}
}

func sectionNames(sp *spy) []string {
	var out []string
	for name := range sp.last.Sections {
		out = append(out, string(name))
	}
	sort.Strings(out)
	return out
}

func wantSections(t *testing.T, sp *spy, want ...string) {
	t.Helper()
	got := sectionNames(sp)
	if len(got) != len(want) {
		t.Fatalf("the comment holds sections %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("the comment holds sections %v, want %v", got, want)
		}
	}
}

func TestASectionWhoseSavedTaskNoLongerListsTheRepositoryLeavesTheComment(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() { saved.files[0] = onPullRequests("evidence", otherRepo) })
	wantSections(t, sp, "review")
}

func TestASectionWhoseSavedTaskStillListsTheRepositoryStays(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() { saved.files[0] = onPullRequests("evidence", otherRepo, appRepo) })
	wantSections(t, sp, "evidence", "review")
}

func TestASectionWhoseSavedTaskListsNoRepositoryStaysForAnyRepository(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence"), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() {})
	wantSections(t, sp, "evidence", "review")
}

func TestASectionWhoseSavedTaskWasDeletedLeavesTheComment(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() { saved.files = saved.files[1:] })
	wantSections(t, sp, "review")
}

func TestASectionWhoseSavedTaskNoLongerStartsOnPullRequestsLeavesTheComment(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() {
		saved.files[0].Spec.On = domain.On{Schedule: []domain.ScheduleOn{{Cron: "0 9 * * *"}}}
	})
	wantSections(t, sp, "review")
}

func TestAnErrorReadingTheSavedTasksKeepsEverySection(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() { saved.files, saved.err = nil, errors.New("the store is down") })
	wantSections(t, sp, "evidence", "review")
}

func TestTheSectionBeingWrittenStaysEvenWhenItsOwnSavedTaskWasJustChanged(t *testing.T) {
	saved := &savedTasks{files: []domain.SpecFile{onPullRequests("evidence", appRepo), onPullRequests("review", appRepo)}}
	r, sp := staleRig(t, saved)
	publishBoth(t, r, func() { saved.files[1] = onPullRequests("review", otherRepo) })
	wantSections(t, sp, "evidence", "review")
}

func TestAServiceWithoutSavedTasksKeepsEverySection(t *testing.T) {
	r, sp := refusedRig(t, blockedByTask{})
	publishBoth(t, r, func() {})
	wantSections(t, sp, "evidence", "review")
}
