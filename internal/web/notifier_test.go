package web

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type watchNotify struct {
	Notify
	watches map[domain.Person]domain.Watches
}

func (w watchNotify) Watches(context.Context) (map[domain.Person]domain.Watches, error) {
	return w.watches, nil
}
func (watchNotify) KnownPeople(context.Context) ([]domain.Person, error) { return nil, nil }
func (watchNotify) PushPeople(context.Context, domain.Repo) ([]domain.Person, error) {
	return nil, nil
}

type pushLog struct{ got []domain.Person }

func (l *pushLog) Send(_ context.Context, p domain.Person, _ PushMessage) error {
	l.got = append(l.got, p)
	return nil
}

type repoSights map[domain.Person]domain.Sight

func (r repoSights) SightOf(_ context.Context, p domain.Person) (domain.Sight, error) {
	return r[p], nil
}

func TestAPushGoesOnlyToWatchersWhoseSightReadsTheTasksRepository(t *testing.T) {
	shopAPI := domain.Repo{Host: "github.com", Path: "example-org/shop-api"}
	shopWeb := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	mia, ken := domain.Person("github.com/1"), domain.Person("github.com/2")
	task := domain.Task{ID: "7", Repo: shopAPI, StartedBy: mia, State: domain.Waiting, Spec: &domain.Spec{Name: "dependency-check"}}
	sees := func(r domain.Repo) domain.Sight {
		return domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: r}}, FetchedAt: start}, "GitHub", start)
	}
	watching := domain.Watches{domain.SpecScope("dependency-check"): true}
	log := &pushLog{}
	deps := Deps{Notify: watchNotify{watches: map[domain.Person]domain.Watches{mia: watching, ken: watching}}, Sights: repoSights{mia: sees(shopAPI), ken: sees(shopWeb)}}
	n := NewNotifier(deps, log)
	n.tellAsk(context.Background(), task, domain.Ask{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which version should the lock file pin?"})
	if !slices.Contains(log.got, mia) || slices.Contains(log.got, ken) {
		t.Errorf("the ask was pushed to %v; want mia, who reads shop-api, and not ken, who reads only shop-web", log.got)
	}
	log.got = nil
	task.State = domain.Done
	n.tellEnd(context.Background(), task)
	if slices.Contains(log.got, ken) {
		t.Errorf("the end was pushed to %v; want no push to ken, who reads only shop-web", log.got)
	}
}
