package github_test

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
)

func TestAnAnswerLinksToItsCommentOnThePullRequestPage(t *testing.T) {
	r := newRig(t)
	deliver(r.hook, "pull_request", "d-1", prPayload("opened", nil), secret)
	ev := r.sink.got[0].Occurrence.Event
	got, ok := r.adapter.AnswerURL(ev, domain.DeliveredData{Target: "pull request #90", ExternalID: "4417", Version: 1})
	if want := "https://github.com/example-org/shop-web/pull/90#issuecomment-4417"; !ok || got != want {
		t.Errorf("link = %q, %v, want %q", got, ok, want)
	}
	if _, ok := r.adapter.AnswerURL(ev, domain.DeliveredData{}); ok {
		t.Error("an answer with no comment id was linked")
	}
	if _, ok := r.adapter.AnswerURL(domain.Event{Source: "github", Context: []byte("{}")}, domain.DeliveredData{ExternalID: "1"}); ok {
		t.Error("an event with no pull request was linked")
	}
}

func TestAHomeFileLinksToItsPageAtTheCommit(t *testing.T) {
	a := &github.Adapter{}
	home := domain.Repo{Host: "github.com", Path: "example-org/team-home"}
	got, ok := a.FileURL(home, "9a8b7c6", "tasks/pr evidence.yaml")
	if want := "https://github.com/example-org/team-home/blob/9a8b7c6/tasks/pr%20evidence.yaml"; !ok || got != want {
		t.Errorf("link = %q, %v, want %q", got, ok, want)
	}
	for name, c := range map[string]struct {
		repo   domain.Repo
		commit domain.Commit
		file   string
	}{
		"another forge": {domain.Repo{Host: "git.example", Path: "example-org/team-home"}, "9a8b7c6", "tasks/a.yaml"},
		"no commit":     {home, "", "tasks/a.yaml"},
		"no file":       {home, "9a8b7c6", ""},
	} {
		if got, ok := a.FileURL(c.repo, c.commit, c.file); ok {
			t.Errorf("%s: linked %q", name, got)
		}
	}
}
