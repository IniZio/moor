package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWithdrawnEarlierVersionShowsItsReasonAndNoLink(t *testing.T) {
	s := &script{id: "142"}
	s.setUp().publish(min2(5, 0), 1, "First try.").publish(min2(6, 0), 2, "Second try.")
	s.add(min2(7, 0), domain.KindPublished, domain.PublishedData{
		Version: 3, Line: "Clean.", EntryURL: "https://results.example/142/v3",
		Withdrew: []domain.Withdrawal{{Version: 1, Reason: "it showed part of a token"}},
	})
	task := domain.Task{ID: "142", State: domain.Done, CreatedAt: start}
	v := buildRun(task, s.rows, start.Add(time.Hour))
	if v.Result == nil || v.Result.Name != "v3" || len(v.Earlier) != 2 {
		t.Fatalf("result %+v, earlier %+v", v.Result, v.Earlier)
	}
	if e := v.Earlier[0]; e.Name != "v2" || e.Withdrawn || e.URL == "" {
		t.Errorf("the standing version = %+v", e)
	}
	if e := v.Earlier[1]; e.Name != "v1" || !e.Withdrawn || e.URL != "" || e.Note != "withdrawn by v3: it showed part of a token" {
		t.Errorf("the withdrawn version = %+v", e)
	}
}
