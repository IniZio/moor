package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// decisions is each task's rows as task host decision, in task order.
func decisions(t *testing.T, s *Store, tasks ...domain.TaskID) string {
	t.Helper()
	var out []string
	for _, task := range tasks {
		list, err := s.BlockedRequests(context.Background(), task)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range list {
			out = append(out, string(task)+" "+b.Host+" "+string(b.Decision))
		}
	}
	return strings.Join(out, ", ")
}

func TestADismissForTheRepositoryCarriesToItsNextTasksUntilNotifyAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	other := newTask("o1", "o1")
	other.Repo.Path = "acme/other"
	for _, task := range []domain.Task{newTask("t1", "t1"), newTask("t2", "t2"), newTask("t3", "t3"), newTask("t4", "t4"), other} {
		mustCreate(t, s, task)
	}
	recordHit(t, s, "t1", "telemetry.example", time.Now())
	recordHit(t, s, "t1", "fonts.example", time.Now())
	recordHit(t, s, "t2", "telemetry.example", time.Now())
	first, err := s.BlockedRequests(ctx, "t1")
	must(t, err)
	must(t, s.DismissForRepo(ctx, []domain.BlockedID{first[0].ID}, "Mia", time.Now()))
	must(t, s.DecideBlocked(ctx, []domain.BlockedID{first[1].ID}, domain.Dismissed, "Mia", time.Now()))
	recordHit(t, s, "t3", "telemetry.example", time.Now())
	recordHit(t, s, "t3", "fonts.example", time.Now())
	recordHit(t, s, "o1", "telemetry.example", time.Now())
	other3 := domain.BlockedHit{Task: "t3", Proxy: domain.BoxProxy, Host: "telemetry.example", Port: 443, Method: "POST", Path: "/v1", Entry: "POST /v1", Reason: domain.DenyHost, At: time.Now()}
	must(t, s.RecordBlocked(ctx, other3))
	want := "t1 telemetry.example dismissed_repo, t1 fonts.example dismissed, t2 telemetry.example dismissed_repo, " +
		"t3 telemetry.example dismissed_repo, t3 fonts.example , t3 telemetry.example , o1 telemetry.example "
	if got := decisions(t, s, "t1", "t2", "t3", "o1"); got != want {
		t.Fatalf("after a dismiss for the repository:\n got %q\nwant %q", got, want)
	}
	carried, err := s.BlockedRequests(ctx, "t3")
	if err != nil || carried[0].DecidedBy != "" || !carried[0].DecidedAt.IsZero() {
		t.Fatalf("a carried row is %+v, %v; want no decider so Done leaves it out", carried[0], err)
	}
	must(t, s.NotifyAgain(ctx, []domain.BlockedID{carried[0].ID}))
	recordHit(t, s, "t4", "telemetry.example", time.Now())
	want = "t1 telemetry.example , t1 fonts.example dismissed, t2 telemetry.example , t3 telemetry.example , t3 fonts.example , t3 telemetry.example , t4 telemetry.example "
	if got := decisions(t, s, "t1", "t2", "t3", "t4"); got != want {
		t.Fatalf("after notify again:\n got %q\nwant %q", got, want)
	}
	scope := domain.BlockedScope{Lines: []domain.BlockedLine{{Host: "fonts.example", Port: 443, Entry: "GET /"}}, Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}}
	if n, err := s.SettleBlocked(ctx, scope, domain.AllowedRepo, "Mia", time.Now()); err != nil || n != 2 {
		t.Fatalf("an allow for the repository settled %d, %v; want the dismissed row and the open one", n, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
