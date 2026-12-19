package answer_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAFailureReasonPostsItsHeadAndNotTheScreenBelowIt(t *testing.T) {
	r, sp := runPageRig(t)
	id := r.running("evidence")
	lose(t, r, id, domain.StuckFailure("Overwrite package-lock.json?\n❯ Yes, overwrite\n  No, keep the file"))
	got := sp.last.Sections["evidence"]
	if got.Failure != "nobody answered a terminal prompt" || got.RunURL != "https://portal.example.test/tasks/"+string(id) {
		t.Errorf("section %+v", got)
	}
}
