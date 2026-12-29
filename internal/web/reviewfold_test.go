package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheReviewLineMoorTypesFoldsToTheReviewPrompt(t *testing.T) {
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", domain.ReviewLine("Check your page:\n  does it show the output?"))
	th := threadOf(&promptLine{Text: "Do it", At: start, Review: "Check your page: does it show the output?"}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person source" {
		t.Fatalf("items = %q, want the prompt, then the review as a folded line", got)
	}
	if r := th.Items[1]; r.Line != "Review by moor" || r.Paras[0] != "Check your page: does it show the output?" {
		t.Errorf("review line = %+v, want it to open to the review prompt", r)
	}
}
