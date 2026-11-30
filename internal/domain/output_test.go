package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func rowOf(t *testing.T, seq int64, kind domain.EventKind, data any) domain.EventRow {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return domain.EventRow{Seq: seq, At: time.Unix(seq, 0).UTC(), Kind: kind, Data: b}
}

func TestOutputsFoldRepeatsByLinkAndIncludeTheDeliveredAnswer(t *testing.T) {
	pr := "https://github.com/example-org/shop-web/pull/12"
	rows := []domain.EventRow{
		rowOf(t, 1, domain.KindOutput, domain.OutputData{Kind: domain.OutputPullRequest, URL: pr, Title: "Fix checkout", Draft: true}),
		rowOf(t, 2, domain.KindNote, domain.NoteData{Text: "pr"}),
		rowOf(t, 3, domain.KindOutput, domain.OutputData{Kind: domain.OutputPullRequest, URL: pr, Title: "Fix checkout", Draft: true}),
		rowOf(t, 4, domain.KindOutput, domain.OutputData{Kind: domain.OutputPullRequest, URL: pr}),
		rowOf(t, 5, domain.KindDelivered, domain.DeliveredData{Target: "pull request #90", ExternalID: "77"}),
		rowOf(t, 6, domain.KindDelivered, domain.DeliveredData{Target: "pull request #90", ExternalID: "78", URL: pr + "#issuecomment-78"}),
	}
	got := domain.OutputsOf(rows)
	want := []domain.Output{
		{OutputData: domain.OutputData{Kind: domain.OutputPullRequest, URL: pr, Title: "Fix checkout"}, At: time.Unix(1, 0).UTC()},
		{OutputData: domain.OutputData{Kind: domain.OutputComment, URL: pr + "#issuecomment-78", Title: "Reply on pull request #90"}, At: time.Unix(6, 0).UTC()},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("outputs %+v, want %+v", got, want)
	}
}

func TestAnAnswerLinkNamesItsCommentOnlyWhenTheTargetHasOne(t *testing.T) {
	target := domain.DeliveryTarget{Label: "pull request #90", Link: "https://github.com/example-org/shop-web/pull/90#issuecomment-" + domain.AnswerIDMark}
	if got := target.AnswerURL("78"); got != "https://github.com/example-org/shop-web/pull/90#issuecomment-78" {
		t.Errorf("answer link %q", got)
	}
	if got := (domain.DeliveryTarget{}).AnswerURL("78"); got != "" {
		t.Errorf("a target with no link gave %q", got)
	}
}
