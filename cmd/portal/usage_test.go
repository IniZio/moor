package main

import (
	"context"
	"os"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunnerReadsTheClaudeTranscriptAndTheTaskKeepsWhatItSpentAndItsModel(t *testing.T) {
	t.Parallel()
	transcript, err := os.ReadFile("../../internal/adapter/transcript/testdata/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.host.harness, m.host.transcript = "claude", string(transcript)
	m.run(t, p.addr)
	id := p.startTask("Run the quick check")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	close(m.sessions.end(string(id)))
	eventually(t, "the task ended", stateIs(t, db, id, domain.Failed))
	eventually(t, "the usage kept", func() bool {
		got, _ := db.Usages(context.Background(), []domain.TaskID{id})
		return got[id] == domain.Usage{Steps: 4, Tokens: 3907, Model: "claude-sonnet-5-1"}
	})
	got, _ := db.Load(context.Background(), id)
	if got.Lock == nil || got.Lock.Model != "claude-sonnet-5-1" || got.Lock.Unknown["model"] != "" {
		t.Errorf("the lock %+v, want the transcript's model", got.Lock)
	}
}
