package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
)

// One allowed repository whose settings do not parse makes every mention in every channel fail to read, so each is
// given up after its tries.
func TestReviewOneUnreadableRepositorySettingsBreakEveryChannel(t *testing.T) {
	t.Parallel()
	a, b := domain.Repo{Host: "github.com", Path: "oursky/a"}, domain.Repo{Host: "github.com", Path: "oursky/b"}
	r := slackRepos{
		allowed: func(context.Context) ([]domain.Repo, error) { return []domain.Repo{a, b}, nil },
		spec: func(_ context.Context, sr domain.SettingsRepo) (domain.RepoSpec, error) {
			repo, _ := sr.Repo()
			if repo == b {
				return domain.RepoSpec{}, errors.New("repo spec v3: bad yaml")
			}
			return domain.RepoSpec{Slack: domain.SlackKey{Channel: "#shop"}}, nil
		},
	}
	got, err := r.InChannel(context.Background(), slack.ChannelRef{ID: "C1", Name: "shop"})
	if err != nil || len(got) != 1 {
		t.Errorf("InChannel = %v, %v; want [%v] despite %v's settings", got, err, a, b)
	}
}
