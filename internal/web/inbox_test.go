package web

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestADiffExcerptKeepsTheChangedLinesWithTwoLinesAroundThem(t *testing.T) {
	var lines []domain.DiffLine
	for i := range 12 {
		lines = append(lines, domain.DiffLine{Text: string(rune('a' + i))})
	}
	lines[5].Kind = domain.DiffAdded
	var got []string
	for _, l := range diffExcerpt(lines) {
		got = append(got, l.Text)
	}
	if want := "… d e f g h …"; strings.Join(got, " ") != want {
		t.Fatalf("excerpt %q, want %q", strings.Join(got, " "), want)
	}
	if same := diffExcerpt(lines[:3]); !slices.Equal(same, lines[:3]) {
		t.Fatalf("a diff with no change was cut to %v", same)
	}
}

func TestAQuestionIsSplitIntoItsTitleAndItsReason(t *testing.T) {
	for _, tc := range []struct{ text, head, body string }{
		{"Which plan name? The guide says Shop.", "Which plan name?", "The guide says Shop."},
		{"Use the staging bucket\nIt is empty now.", "Use the staging bucket", "It is empty now."},
		{"Hello or howdy?", "Hello or howdy?", ""},
	} {
		if head, body := questionParts(tc.text); head != tc.head || body != tc.body {
			t.Errorf("%q split into %q and %q, want %q and %q", tc.text, head, body, tc.head, tc.body)
		}
	}
}

func TestAProposalApplyRefusedIsOffWithItsReasonAboveTheChangeAndDropStaysLive(t *testing.T) {
	d := inboxDetail{inboxCard: inboxCard{Key: "ask-1", Act: actDecide, AskID: "1", TaskID: "7", Apply: "Apply to v3", Head: "Let it read PyPI"}}
	draw := func(d inboxDetail) string {
		var b strings.Builder
		if err := inboxEvent(d).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		if err := inboxAnswerBar(d).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	drawn(t, "an applicable proposal", draw(d), []string{"Apply to v3", "value=\"Apply\""}, []string{"disabled", "apply-refused"})
	d.Refusal = "This proposal cannot be applied: line 12: GET names no path."
	refused := draw(d)
	drawn(t, "a refused proposal", refused,
		[]string{"disabled", `<p class="mo-dl-text mo-dl-refused" id="apply-refused">` + d.Refusal + "</p>", "value=\"Drop\" hx-post"}, []string{"value=\"Apply\""})
	if strings.Count(refused, d.Refusal) != 1 {
		t.Errorf("a refused proposal says its refusal more than once: %s", refused)
	}
}

func TestTheEmptyInboxPaneSaysWhatLandsHereAndLinksToRepositories(t *testing.T) {
	var b strings.Builder
	if err := inboxPane(nil, false, false).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Nothing waits on you.", "Questions, proposals and blocked requests from tasks you started or watch land here.", `href="/repos"`, ">Repositories<"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the empty pane draws %s, want %q", b.String(), want)
		}
	}
}
