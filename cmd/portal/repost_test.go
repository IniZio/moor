package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func (r *hookRig) turnEnds(id string) {
	r.t.Helper()
	tasks, _ := r.tasks()
	if _, err := tasks.Report(context.Background(), domain.TaskID(id), task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}); err != nil {
		r.t.Fatal(err)
	}
}

func TestACommentGitHubTookDespiteA503IsPostedOnce(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusServiceUnavailable, Made: true})
	if err := r.publish(id, "d1", "pass: 3 passed"); err != nil {
		t.Fatal(err)
	}
	if got := r.load(id); got.State != domain.Done || len(r.fake.Comments()) != 1 {
		t.Errorf("task %s, %d comments", got.State, len(r.fake.Comments()))
	}
}

func (r *hookRig) wantUnposted(id string) {
	r.t.Helper()
	r.settle()
	const why = "the comment could not be posted: GitHub answered 403"
	if got := r.load(id); got.State != domain.Failed || !strings.HasPrefix(got.Failure, why) {
		r.t.Fatalf("task %s, failure %q", got.State, got.Failure)
	}
	if got := r.checkOf(); got.Status != "completed" || got.Conclusion != "neutral" || !strings.HasPrefix(got.Title, why) {
		r.t.Errorf("check %+v", got)
	}
	page := r.runPage(id)
	for _, want := range []string{"The comment could not be posted.", "Post again", "/api/tasks/" + id + "/repost", "/api/tasks/" + id + "/retry", "https://results.example/pages/" + id} {
		if !strings.Contains(page, want) {
			r.t.Errorf("the Run page lacks %q", want)
		}
	}
}

func TestAResultThatCannotBePostedEndsTheTaskAndAPersonPostsItAgain(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	r.fake.Break(githubtest.Outage{N: 2, Status: http.StatusForbidden})
	if err := r.publish(id, "d1", "pass: 3 passed"); err == nil {
		t.Fatal("the failed post was not reported")
	}
	if got := r.load(id); got.State != domain.Delivering {
		t.Fatalf("task %s while the agent works", got.State)
	}
	r.turnEnds(id)
	if err := r.portal.answers.Sweep(context.Background(), r.portal.owing); err != nil {
		t.Fatal(err)
	}
	r.wantUnposted(id)
	press := hx(req{method: http.MethodPost, path: "/api/tasks/" + id + "/repost", person: "Ken"})
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusServiceUnavailable})
	r.do(press).has(t, http.StatusConflict, "The comment could not be posted: GitHub answered 503.")
	r.do(press).has(t, http.StatusOK, "Posted. The task is done.")
	r.settle()
	if got := r.load(id); got.State != domain.Done || got.Failure != "" || len(r.fake.Comments()) != 1 {
		t.Errorf("task %s, failure %q, %d comments", got.State, got.Failure, len(r.fake.Comments()))
	}
	if got := r.checkOf(); got.Conclusion != "success" || got.Title != "3 passed" {
		t.Errorf("check %+v", got)
	}
	r.do(press).has(t, http.StatusConflict, "This task has no comment left to post")
}

func TestAPortalThatStartsPostsWhatWasStuckDelivering(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{evidenceOnly: evidenceSpec})
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusForbidden})
	if err := r.publish(id, "d1", "pass: 3 passed"); err == nil {
		t.Fatal("the failed post was not reported")
	}
	r.turnEnds(id)
	_, stop, err := build(context.Background(), r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	eventually(t, "the comment of the stuck task", func() bool {
		return r.load(id).State == domain.Done && len(r.fake.Comments()) == 1
	})
}
