package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestEveryFailureClassOffersReRunAndADraftIsTriedAgainInstead(t *testing.T) {
	reasons := []string{"no such cause", "time limit reached"}
	for _, c := range failClasses {
		reasons = append(reasons, c.words[0])
	}
	for _, reason := range reasons {
		plain := domain.Task{State: domain.Failed, Failure: reason}
		if v := failOf(plain, &timeline{}); !strings.Contains(strings.ToLower(v.Next), "re-run it") || !actionsOf(plain).Rerun {
			t.Errorf("%q: next step %q, Re-run shown %v", reason, v.Next, actionsOf(plain).Rerun)
		}
		draft := domain.Task{State: domain.Failed, Failure: reason, DraftOf: "Dependency check", Spec: &domain.Spec{Name: "Dependency check"}, Event: &domain.Event{}}
		if v := failOf(draft, &timeline{}); strings.Contains(strings.ToLower(v.Next), "re-run") || !strings.Contains(strings.ToLower(v.Next), "try it again from the editor") || actionsOf(draft).Rerun {
			t.Errorf("draft %q: next step %q, Re-run shown %v", reason, v.Next, actionsOf(draft).Rerun)
		}
	}
}
