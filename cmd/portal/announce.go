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

// newAnnouncer posts what saved tasks that notify slack found to the channel each repository's settings name, as the
// bot whose token is the organisation secret slack, read at each post.
func newAnnouncer(cfg config, db *store.Store, svc *settings.Service, notes answer.SlackNotes) *answer.Announcer {
	specs := latestSpec(db)
	return answer.NewAnnouncer(answer.AnnounceDeps{
		Reads: db,
		Spec:  taskSpecOf(db),
		Channel: func(ctx context.Context, repo domain.Repo) (string, error) {
			s, err := specs(ctx, repo)
			return s.Channel, err
		},
		Post: &slack.Client{API: slack.API, HTTP: &http.Client{Timeout: slackTimeout}, Token: func(ctx context.Context) (string, error) {
			return svc.OrgSecret(ctx, domain.SecretKey(string(domain.NotifySlack), domain.FieldValue))
		}},
		Notes:     notes,
		PublicURL: cfg.publicURL,
	})
}
