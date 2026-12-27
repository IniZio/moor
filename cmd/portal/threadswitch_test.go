package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
)

// With the portal wired by assemble, a mention in a channel two repositories name, a home set, shows no card and starts
// one task that owns no repository of its own. Its row is the object form, and this release's store reads it back.
func TestAsWiredAChannelTwoRepositoriesNameStartsOneTaskOnNoRepositoryOfItsOwn(t *testing.T) {
	t.Parallel()
	p, cfg := assembledWithHome(t)
	r := newSlackRig(t)
	r.dsn = cfg.database
	db, err := store.Open(context.Background(), cfg.database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	in := func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error) {
		return domain.RepoSpec{Slack: domain.SlackKey{Channel: bothChan}}, nil
	}
	front := newSlackFront(slackSetup{
		api: r.fake.API(), appToken: func(context.Context) (string, error) { return slacktest.AppToken, nil },
		botToken: func(context.Context) (string, error) { return slacktest.BotToken, nil },
		repos:    slackRepos{allowed: p.repos.Allowed, spec: in}, events: p.events, links: db,
	})
	rep := &slackReplica{db: db, events: p.events, front: front}
	rep.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root := r.mentionAndPass(rep, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, found := rep.thread(t, bothChan+"/"+root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want its task started and no card asking which repository", th, found)
	}
	got, err := db.Load(context.Background(), th.Task)
	if err != nil || !got.OwnsNoRepo {
		t.Errorf("task %+v, %v, want one that owns no repository of its own", got, err)
	}
	wantObjectRow(t, cfg.database)
	if _, err := db.TasksOn(context.Background(), "host-a"); err != nil {
		t.Errorf("tasks on a machine: %v", err)
	}
	if list, err := db.ListTasks(context.Background(), domain.TaskFilter{}); err != nil || len(list.Items) != 1 {
		t.Errorf("list %+v, %v, want the one task", list, err)
	}
}

// assembledWithHome is the portal assemble wires on a home repository and the App's repositories, signed in by OIDC so
// Slack's people are known, its provider away.
func assembledWithHome(t *testing.T) (*portal, config) {
	t.Helper()
	gh := githubtest.NewForTest(t)
	gh.AddInstallation("example-org", false, "example-org/shop-web", "example-org/shop-lib")
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, githubtest.TokenFor("4242", []string{"team-home"}))
	if _, err := git.Commit("main", map[string]string{depFile: dependencySpec}); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t, pgtest.SchemaDSN(t))
	cfg.seedSettingsFile, cfg.publicURL = writeSeed(t, appSeed(gh.URL(), key)), slackPublic
	cfg.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()}
	cfg.signIn = signInConfig{mode: signInOIDC, oidc: signin.OIDCConfig{Issuer: "http://127.0.0.1:1/away", ClientID: "portal"}}
	p, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	p.repos.Refresh(context.Background())
	return p, cfg
}

// wantObjectRow fails unless the one task row's repos column is the object a task that owns no repository of its own is
// kept as.
func wantObjectRow(t *testing.T, dsn string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var raw []byte
	if err := conn.QueryRow(ctx, "SELECT repos FROM tasks").Scan(&raw); err != nil {
		t.Fatalf("want the one task row: %v", err)
	}
	var row struct {
		OwnsNoRepo bool `json:"owns_no_repo"`
	}
	if err := json.Unmarshal(raw, &row); err != nil || !row.OwnsNoRepo {
		t.Errorf("repos %s, %v, want the object form with owns_no_repo", raw, err)
	}
}
