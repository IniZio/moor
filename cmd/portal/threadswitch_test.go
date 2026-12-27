package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// earlierRepo is one entry of a task row's repos column as the release before reads it: a list of these and nothing else.
type earlierRepo struct {
	Host         string               `json:"host"`
	Path         string               `json:"path"`
	Actions      []domain.ForgeAction `json:"actions"`
	DefaultPaths []string             `json:"default_paths,omitempty"`
	Pushes       []struct {
		Branches []string `json:"branches"`
		Paths    []string `json:"paths,omitempty"`
	} `json:"pushes,omitempty"`
	RuleOnly bool   `json:"rule_only,omitempty"`
	Commit   string `json:"commit,omitempty"`
}

// With the portal wired as build.go wires it, a mention in a channel two repositories name, a home set, shows the card
// that asks which repository and makes no task, as the release before does. Every task row this release writes, a
// mention's start on one repository too, still reads as the release before reads it, so a replica of that release and a
// rollback to it serve every task.
func TestAsWiredAChannelTwoRepositoriesNameAsksAndEveryRowReadsInTheEarlierRelease(t *testing.T) {
	t.Parallel()
	r := markedRig(t)
	r.home = slackHome
	r.threads = threadStarts
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	if th, _ := p.thread(t, bothChan+"/"+root.TS); th.Task != "" || len(r.bots()) != 1 || r.bots()[0].Text != askCard {
		t.Errorf("task %q, posted %+v, want only the card %q", th.Task, r.bots(), askCard)
	}
	r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "shop-api " + slackLine})
	if n := wantEarlierReads(t, r.dsn); n != 2 {
		t.Errorf("%d task rows, want the two starts on one repository", n)
	}
}

// wantEarlierReads fails for each task row whose repos column the release before cannot read, and counts the rows.
func wantEarlierReads(t *testing.T, dsn string) int {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "SELECT id, repos FROM tasks")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			t.Fatal(err)
		}
		var earlier []earlierRepo
		if err := json.Unmarshal(raw, &earlier); err != nil {
			t.Errorf("task %s: the release before cannot read its repos %s: %v", id, raw, err)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}
