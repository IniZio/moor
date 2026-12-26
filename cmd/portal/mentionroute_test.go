package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// A mention delivered twice to each of two portals on one database is one line of the task that opened the pull request.
func TestAMentionReachesItsTaskOnceThroughTwoPortals(t *testing.T) {
	t.Parallel()
	r, hook := commentRig(t)
	second := secondPortal(t, r)
	id := r.startTask("add the export")
	tasks, db := r.tasks()
	ctx := context.Background()
	if _, err := tasks.RecordOutput(ctx, id, domain.OutputData{Kind: domain.OutputPullRequest, URL: "https://github.com/example-org/shop-web/pull/90", Title: "Add the export"}); err != nil {
		t.Fatal(err)
	}
	const said = "@moor-app add a test for the export"
	comment := r.fake.AddComment(githubtest.Comment{Repo: "example-org/shop-web", Number: 90, Author: "kai", Body: said})
	ev := githubtest.CommentEvent{Repo: "example-org/shop-web", Number: 90, Commenter: "kai", Body: said, CommentID: comment, DeliveryID: "mention-guid"}
	replies := append(sendAll(t, r.fake, ev, hook, second), sendAll(t, r.fake, ev, hook, second)...)
	if firsts := firstTakers(t, replies); firsts != 1 {
		t.Errorf("%d portals took the mention as new, want 1", firsts)
	}
	r.checkRow("the mention", "mention-guid", "passed to task "+string(id))
	rows, err := db.EventsAfter(ctx, id, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	where := fmt.Sprintf("https://github.com/example-org/shop-web/pull/90#issuecomment-%d", comment)
	heard := linesFromOutside(t, rows)
	if len(heard) != 1 || heard[0].Writer() != "kai on GitHub" || heard[0].Origin.URL != where || heard[0].Text != said {
		t.Fatalf("the task's lines from GitHub %+v, want kai's comment once with its address", heard)
	}
	page := r.do(get("Mia", "/tasks/"+string(id)))
	page.has(t, http.StatusOK, "kai on GitHub", "add a test for the export")
}

func firstTakers(t *testing.T, replies []answered) int {
	t.Helper()
	n := 0
	for i, got := range replies {
		if !got.Duplicate {
			n++
		}
		t.Logf("delivery %d to portal %d: duplicate=%v outcome=%q", i+1, i%2+1, got.Duplicate, got.Outcome)
	}
	return n
}

func linesFromOutside(t *testing.T, rows []domain.EventRow) []domain.MessageData {
	t.Helper()
	var out []domain.MessageData
	for _, row := range rows {
		var d domain.MessageData
		if row.Kind == domain.KindMessage && json.Unmarshal(row.Data, &d) == nil && d.Origin != nil {
			out = append(out, d)
			t.Logf("message row: id=%s writer=%q at=%s held=%s text=%q", d.ID, d.Writer(), d.Origin.URL, d.Held, d.Text)
		}
	}
	return out
}
