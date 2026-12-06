package settings_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// forge answers each fetch with the list or failure set last.
type forge struct {
	repos []domain.Repo
	err   error
}

func (f *forge) Repositories(context.Context) ([]domain.Repo, error) { return f.repos, f.err }

type clockAt struct{ t time.Time }

func (c *clockAt) Now() time.Time { return c.t }

var (
	shopRepo = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	apiRepo  = domain.Repo{Host: "github.com", Path: "example-org/api"}
)

func TestAForgeThatFailsAfterAGoodFetchKeepsTheListAndSaysHowOldItIs(t *testing.T) {
	ctx := context.Background()
	f, clock := &forge{repos: []domain.Repo{shopRepo}}, &clockAt{time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}
	l := settings.NewRepoList(f, clock, nil)
	if got, err := l.Allowed(ctx); err != nil || !reflect.DeepEqual(got, []domain.Repo{shopRepo}) {
		t.Fatalf("first read = %v, %v", got, err)
	}
	f.repos, f.err = nil, errors.New("GitHub could not be reached (rate limit)")
	clock.t = clock.t.Add(12 * time.Minute)
	l.Refresh(ctx)
	if got, err := l.Allowed(ctx); err != nil || !reflect.DeepEqual(got, []domain.Repo{shopRepo}) {
		t.Errorf("after a failed fetch = %v, %v, want the last good list", got, err)
	}
	if got, want := l.Note(ctx), "The repository list is 12 minutes old: GitHub could not be reached (rate limit)."; got != want {
		t.Errorf("note = %q, want %q", got, want)
	}
	f.repos, f.err = []domain.Repo{shopRepo}, nil
	l.Refresh(ctx)
	if got := l.Note(ctx); got != "" {
		t.Errorf("note after a good fetch = %q, want none", got)
	}
}

func TestAForgeThatFailsFromTheStartSaysThereIsNoList(t *testing.T) {
	ctx := context.Background()
	l := settings.NewRepoList(&forge{err: errors.New("GitHub could not be reached (bad credentials)")}, &clockAt{}, nil)
	if _, err := l.Allowed(ctx); !errors.Is(err, domain.ErrNoRepositoryList) {
		t.Errorf("read with no list = %v, want ErrNoRepositoryList", err)
	}
	if got, want := l.Note(ctx), "There is no repository list yet: GitHub could not be reached (bad credentials)."; got != want {
		t.Errorf("note = %q, want %q", got, want)
	}
}

func TestAFetchSaysWhenTheForgeIsNotSetUpAndClearsItOnceItIs(t *testing.T) {
	ctx := context.Background()
	f := &forge{err: fmt.Errorf("%w", domain.ErrNotConnected)}
	l := settings.NewRepoList(f, &clockAt{time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)}, nil)
	if got := l.List(ctx); !got.NotConnected {
		t.Errorf("list after a fetch with no app = %+v, want NotConnected", got)
	}
	f.err = errors.New("GitHub could not be reached (rate limit)")
	l.Refresh(ctx)
	if got := l.List(ctx); got.NotConnected {
		t.Errorf("list after another failure = %+v, want NotConnected cleared", got)
	}
	f.err = domain.ErrNotConnected
	l.Refresh(ctx)
	f.repos, f.err = []domain.Repo{shopRepo}, nil
	l.Refresh(ctx)
	if got := l.List(ctx); got.NotConnected || got.Failure != "" {
		t.Errorf("list after a good fetch = %+v, want it cleared", got)
	}
}

func TestOnlyARepositoryAFetchAddsJoinsAndOnlyOnce(t *testing.T) {
	ctx := context.Background()
	f := &forge{repos: []domain.Repo{shopRepo}}
	var told [][]domain.Repo
	l := settings.NewRepoList(f, &clockAt{time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}, func(r []domain.Repo) { told = append(told, r) })
	l.Refresh(ctx)
	f.repos = []domain.Repo{shopRepo, apiRepo}
	l.Refresh(ctx)
	l.Refresh(ctx)
	f.err = errors.New("down")
	l.Refresh(ctx)
	f.err = nil
	l.Refresh(ctx)
	if want := [][]domain.Repo{{apiRepo}}; !reflect.DeepEqual(told, want) {
		t.Errorf("told %v, want %v: the first list is the baseline and the same list again adds nothing", told, want)
	}
}
