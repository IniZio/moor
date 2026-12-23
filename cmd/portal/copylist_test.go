package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A route of copies answers for the repositories the task's list of copies holds, and the list has GitHub's only: a
// repository on another host that the row names is a 404, as a repository the row lacks is.
func TestACopyRouteAnswers404ForARepositoryOnAnotherHostThatTheRowNames(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	task := armOf("81", "81", true)
	task.Repos = append(task.Repos, domain.TaskRepo{Repo: domain.Repo{Host: "gitlab.com", Path: "example-org/tools"}, Actions: []domain.ForgeAction{domain.ForgeRead}})
	a.seed(task)
	box := newTokens(a.key).mint("81", domain.BoxProxy)
	body := `{"version":0,"branches":[],"pulls":[]}`
	for _, path := range []string{"/internal/tasks/%s/copies/gitlab.com/example-org/tools", "/internal/tasks/%s/copies/GitLab.com/Example-Org/Tools"} {
		a.do(copyReq(http.MethodGet, "81", box, path, "")).has(t, http.StatusNotFound)
		a.do(copyReq(http.MethodPut, "81", box, path, body)).has(t, http.StatusNotFound)
	}
	a.do(copyReq(http.MethodPut, "81", box, "/internal/tasks/%s/copies/github.com/example-org/home", body)).has(t, http.StatusOK)
}
