package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestThePlanSitsAfterTheFirstPersonLine(t *testing.T) {
	s := new(script)
	s.add(1, domain.KindPlan, domain.PlanData{Entries: []domain.PlanEntry{{Text: "a", Status: "completed"}}})
	s.add(2, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "on it"})
	for _, source := range []string{"", "PR evidence · run by Mia"} {
		th := threadOf(&promptLine{By: "Mia", Text: "do it", At: start, Source: source}, s.rows, nil, "")
		if th.Plan == nil || th.Lead != 1 || len(th.Items) < 2 {
			t.Fatalf("source %q: lead = %d, items = %+v", source, th.Lead, th.Items)
		}
		if k := th.Items[0].Kind; k != itemPerson && k != itemSource {
			t.Errorf("source %q: item one = %v, want the person or source line", source, k)
		}
	}
	if th := threadOf(nil, s.rows, nil, ""); th.Lead != 0 {
		t.Errorf("no prompt: lead = %d", th.Lead)
	}
}
