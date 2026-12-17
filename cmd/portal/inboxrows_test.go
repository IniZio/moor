package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const raisedReport = "# Checkout\n\n## Cart\n\n| Case | Steps | Result |\n|---|---|---|\n" +
	"| `cart-total` | Open the cart | Pass |\n" +
	"| `cart-badge` | Add two items | Looks off<br>the badge covers the price |\n" +
	"| `cart-pay` | Pay with a card | Blocked<br>needs a test card |\n" +
	"| `cart-undo` | Remove an item | Looks off |\n\n## cart-pay\n\nA test card would unblock it.\n"

// endedWith has Mia's task publish a markdown report and then end.
func endedWith(t *testing.T, a *app, report string) string {
	t.Helper()
	id := runningPlain(t, a, "")
	a.do(markdownReq(id, a.taskToken(id), "k1", "", report)).has(t, http.StatusOK)
	_, db := a.tasks()
	task, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	task.State, task.EndedAt = domain.Done, time.Now().Add(-time.Minute)
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: task}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAnEndedTasksRowCountsTheRowsOfItsReportThatNeedAPersonAndItsDetailListsThem(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	id := endedWith(t, a, raisedReport)
	list := inboxOf(a, "Mia")
	list.has(t, http.StatusOK, "2 Looks off · 1 Blocked")
	if strings.Contains(list.body, "Done: Result page") {
		t.Errorf("the row still reads Done: Result page: %s", list.body)
	}
	detail := inboxDetails(a, "Mia")
	detail.has(t, http.StatusOK, "cart-badge", "the badge covers the price", "cart-undo", "cart-pay", "needs a test card",
		`href="/results/`+id+`/1#cart-pay"`)
	if strings.Contains(detail.body, "cart-total") {
		t.Errorf("a passing row is listed: %s", detail.body)
	}
}

func TestAnEndedTaskWhoseReportHasNoRowToLookAtKeepsItsResultPageLine(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	endedWith(t, a, "# Checkout\n\n| Case | Result |\n|---|---|\n| cart-total | Pass |\n")
	inboxOf(a, "Mia").has(t, http.StatusOK, "Done: ")
}
