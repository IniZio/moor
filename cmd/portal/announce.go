package main

import (
	"context"
	"net/http"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// slackTimeout bounds a post, so a slow Slack holds the notifier's round for no longer.
const slackTimeout = 15 * time.Second

// channelOf is the channel a repository's slack key names, empty for nowhere.
func channelOf(specs func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error)) func(context.Context, domain.SettingsRepo) (string, error) {
	return func(ctx context.Context, sr domain.SettingsRepo) (string, error) {
		s, err := specs(ctx, sr)
		return s.Slack.Channel, err
	}
}

// newAnnouncer posts what saved tasks that notify slack found to the channel each repository's settings name, as the
// bot whose token is the organisation secret slack, read at each post.
func newAnnouncer(cfg config, db *store.Store, svc *settings.Service, notes answer.SlackNotes) *answer.Announcer {
	specs := latestSpec(db)
	return answer.NewAnnouncer(answer.AnnounceDeps{
		Reads:     db,
		Spec:      taskSpecOf(db),
		Channel:   channelOf(specs),
		Post:      &slack.Client{API: slack.API, HTTP: &http.Client{Timeout: slackTimeout}, Token: orgSecret(svc, string(domain.NotifySlack))},
		Notes:     notes,
		PublicURL: cfg.publicURL,
	})
}
