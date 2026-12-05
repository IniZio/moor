package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// oneConn caps the portal's pool at one connection, so a call that holds one and asks the pool for a second waits
// until its deadline instead of passing.
func oneConn(c *config) { c.dbMaxConns = 1 }

// soon is a deadline long enough for a call that holds one connection at a time.
func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestADeliveryOnAColdRepositoryListNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := hookRigOf(t, defaultHome(), true, oneConn)
	q := signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)
	q.ctx = soon(t)
	r.do(q).has(t, http.StatusAccepted, "started 2 of 2")
}

func TestAPublishNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/pr-evidence.yaml": evidenceSpec + "harness: cursor\n"}, oneConn)
	r.portal.repos.Refresh(context.Background())
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	_, err := r.portal.answers.Publish(soon(t), domain.TaskID(id), task.PublishInput{Line: "Five of five flows passed.", EntryURL: "https://results.example/pages/" + id, Digest: "d1"})
	if err != nil {
		t.Fatal(err)
	}
	if c := r.fake.Comments(); len(c) != 1 || !strings.Contains(c[0].Body, "Five of five flows passed.") {
		t.Errorf("comments = %+v", c)
	}
}
