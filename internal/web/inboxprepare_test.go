package web

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type prepareRepos struct {
	RepositoryService
	infos []domain.RepositoryInfo
}

func (p prepareRepos) Repositories(context.Context) ([]domain.RepositoryInfo, error) {
	return p.infos, nil
}

type prepareTasks struct {
	TaskReader
	have map[domain.TaskID]domain.Task
}

func (p prepareTasks) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	if t, ok := p.have[id]; ok {
		return t, nil
	}
	return domain.Task{}, domain.ErrNotFound
}

func TestAFailedPrepareIsOfferedToThoseWhoCanPushAndNotToThoseWhoOnlyRead(t *testing.T) {
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs"}
	failed := func(task domain.TaskID) []domain.RepositoryMachine {
		return []domain.RepositoryMachine{{Rows: []domain.WarmRow{{Phase: domain.WarmFailed, Task: task, Failure: "make: boom"}}}}
	}
	s := &server{deps: Deps{
		Repositories: prepareRepos{infos: []domain.RepositoryInfo{
			{Repo: shop, Allowed: true, Setup: "make setup", Machines: failed("1")},
			{Repo: docs, Allowed: true, Setup: "make docs", Machines: failed("")},
		}},
		Tasks: prepareTasks{have: map[domain.TaskID]domain.Task{"1": {ID: "1", Repo: shop, State: domain.Cancelled}}},
	}}
	now := time.Now()
	reach := func(push bool) context.Context {
		r := domain.Reach{FetchedAt: now, Repos: []domain.RepoAccess{{Repo: shop, Push: push}, {Repo: docs, Push: push}}}
		return context.WithValue(context.Background(), sightKey{}, domain.SightOf(r, "GitHub", now))
	}
	if got := s.prepareFailures(reach(true)); len(got) != 1 || got[0].Task.ID != "1" || got[0].Row.Failure != "make: boom" {
		t.Errorf("a person who can push is offered %+v, want the shop-web failure and not the one with no task", got)
	}
	if got := s.prepareFailures(reach(false)); len(got) != 0 {
		t.Errorf("a person who can only read is offered %+v", got)
	}
	if got := s.prepareFailures(context.Background()); len(got) != 1 {
		t.Errorf("a person with no limit is offered %+v", got)
	}
}
