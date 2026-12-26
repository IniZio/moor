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
	if v.result() == nil || v.result().Name != "v3" || len(v.Outputs[0].Earlier) != 2 {
		t.Fatalf("result %+v, earlier %+v", v.result(), v.Outputs[0].Earlier)
	}
	if e := v.Outputs[0].Earlier[0]; e.Name != "v2" || e.Withdrawn || e.URL == "" {
		t.Errorf("the standing version = %+v", e)
	}
	if e := v.Outputs[0].Earlier[1]; e.Name != "v1" || !e.Withdrawn || e.URL != "" || e.Note != "withdrawn by v3: it showed part of a token" {
		t.Errorf("the withdrawn version = %+v", e)
	}
}
