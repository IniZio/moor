package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/domain"
)

// reasonNote is a note of a title that holds a question mark, then two lines of reason with a blank line between.
const reasonNote = "Open the files host? The report links them\nThe agent reads files kept there.\n\nIt links https://files.example.com/a/very/long/address once a day."

// proposeNote keeps a proposal of the settings over version base with the given note, tied to task when it is not empty.
func (s *settingsRig) proposeNote(task, note string) domain.Ask {
	s.t.Helper()
	if task != "" {
		s.seed(on(seeded(task, 5, domain.Waiting, "Kim"), shopWeb))
	}
	got, err := s.store().AddAsk(context.Background(), domain.Ask{
		Task: domain.TaskID(task), Key: "n" + task, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: note,
		Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 2, Text: s.proposed},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

// textsOf is the text of each element of the page under root that keep takes, in order.
func textsOf(t *testing.T, body string, keep func(*html.Node) bool) []string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatalf("the page does not parse: %v", err)
	}
	var out []string
	for _, n := range htmlFind(doc, keep) {
		out = append(out, htmlText(n))
	}
	return out
}

func hasClass(n *html.Node, class string) bool {
	return slices.Contains(strings.Fields(htmlAttr(n, "class")), class)
}

func hasData(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func TestTheCardOfAProposalDrawsItsReasonUnderItsTitleInOneElementWithItsLineBreaks(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.proposeNote("", reasonNote)
	page := s.ana.call(get("", "/inbox?item=ask-1"))
	page.has(t, http.StatusOK)
	titles := textsOf(t, page.body, func(n *html.Node) bool { return n.Data == "h2" && hasClass(n, "mo-dl-event-title") })
	reasons := textsOf(t, page.body, func(n *html.Node) bool { return hasData(n, "data-reason") })
	wantReason := "The agent reads files kept there.\nIt links https://files.example.com/a/very/long/address once a day."
	if !slices.Equal(titles, []string{"Open the files host? The report links them"}) || !slices.Equal(reasons, []string{wantReason}) {
		t.Errorf("the card reads the title %q and the reason %q, want the first line as the title and one element holding %q", titles, reasons, wantReason)
	}
}

func TestTheCardOfAOneLineNoteDrawsNoReason(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.proposeNote("", "Open the files host")
	page := s.ana.call(get("", "/inbox?item=ask-1"))
	page.has(t, http.StatusOK, "Open the files host")
	if got := textsOf(t, page.body, func(n *html.Node) bool { return hasData(n, "data-reason") }); len(got) != 0 {
		t.Errorf("a note of one line draws the reason %q", got)
	}
}

func TestTheTaskPageDrawsTheTitleAndReasonOfAProposalAsTheCardDoes(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeNote("27", reasonNote)
	id := strconv.FormatInt(ask.ID, 10)
	inCard := func(n *html.Node) bool { return n.Data == "section" && htmlAttr(n, "id") == "ask-"+id }
	page := s.ana.call(get("", "/tasks/27"))
	page.has(t, http.StatusOK)
	doc, err := html.Parse(strings.NewReader(page.body))
	if err != nil {
		t.Fatal(err)
	}
	cards := htmlFind(doc, inCard)
	if len(cards) != 1 {
		t.Fatalf("the page has %d cards of ask %s, want 1", len(cards), id)
	}
	var titles, reasons []string
	for _, n := range htmlFind(cards[0], func(n *html.Node) bool { return n.Data == "h3" }) {
		titles = append(titles, htmlText(n))
	}
	for _, n := range htmlFind(cards[0], func(n *html.Node) bool { return hasData(n, "data-reason") }) {
		reasons = append(reasons, htmlText(n))
	}
	wantReason := "The agent reads files kept there.\nIt links https://files.example.com/a/very/long/address once a day."
	if !slices.Equal(titles, []string{"Open the files host? The report links them"}) || !slices.Equal(reasons, []string{wantReason}) {
		t.Errorf("the task page reads the title %q and the reason %q, want what the card reads", titles, reasons)
	}
	s.proposeNote("28", "Open the files host")
	if got := textsOf(t, s.ana.call(get("", "/tasks/28")).body, func(n *html.Node) bool { return hasData(n, "data-reason") }); len(got) != 0 {
		t.Errorf("the task page draws the reason %q for a note of one line", got)
	}
}

// longReasonNote is the note the seed gives the proposal of a saved task: a title and a reason of three lines, fourteen rows
// at the width of a phone.
const longReasonNote = "Let Dependency check reach pypi.org to look up Python advisories\n" + longReason

const longReason = "The last four runs listed the Python packages of shop-api and could not look up one advisory for them, so the report said nothing about a third of what the repository installs.\n" +
	"Each of those runs asked for the same two requests, GET https://pypi.org/simple/ and GET https://pypi.org/pypi/example-package/json, and a person refused both while the task was waiting.\n" +
	"The change adds pypi.org with GET only, so a run reads advisories and can write nothing there. Nothing else in the saved task changes, and a run that never meets a Python package never reaches the host."

// reasonToggles are the checkboxes of a page that fold a reason, and the labels that name them.
func reasonToggles(doc *html.Node) (boxes, labels []*html.Node) {
	boxes = htmlFind(doc, func(n *html.Node) bool {
		return n.Data == "input" && htmlAttr(n, "type") == "checkbox" && strings.HasPrefix(htmlAttr(n, "id"), "reason-")
	})
	labels = htmlFind(doc, func(n *html.Node) bool { return n.Data == "label" && strings.HasPrefix(htmlAttr(n, "for"), "reason-") })
	return boxes, labels
}

// parsed is the page that body is, parsed.
func parsed(t *testing.T, body string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatalf("the page does not parse: %v", err)
	}
	return doc
}

func dataNodes(n *html.Node, key string) []*html.Node {
	return htmlFind(n, func(n *html.Node) bool { return hasData(n, key) })
}

// checkFoldedReason checks the card in body: one element whose text is the whole reason, its first four rows closed, the
// rest in a hidden part, an ellipsis a screen reader skips, and one checkbox named Show all with its label.
func checkFoldedReason(t *testing.T, body string) {
	t.Helper()
	doc := parsed(t, body)
	reasons := dataNodes(doc, "data-reason")
	if len(reasons) != 1 {
		t.Fatalf("the card has %d reasons, want 1", len(reasons))
	}
	rest := dataNodes(reasons[0], "data-rest")
	if len(rest) != 1 || !hasClass(rest[0], "hidden") {
		t.Fatalf("the reason holds %d parts that wait for Show all, want 1 that stays hidden", len(rest))
	}
	if got := htmlText(reasons[0]); got != longReason {
		t.Errorf("the element reads %q, want the whole reason", got)
	}
	closed := strings.TrimSuffix(htmlText(reasons[0]), htmlText(rest[0]))
	if n := len([]rune(closed)); n < 120 || n > 180 || !strings.HasPrefix(longReason, closed) || longReason[len(closed)] != ' ' {
		t.Errorf("the closed part is %q, want the first four rows of the reason, cut at the end of a word", closed)
	}
	marks := dataNodes(reasons[0], "data-ellipsis")
	if len(marks) != 1 || htmlAttr(marks[0], "aria-hidden") != "true" {
		t.Errorf("the reason holds %d ellipses, want 1 that a screen reader skips", len(marks))
	}
	boxes, labels := reasonToggles(doc)
	if len(boxes) != 1 || len(labels) != 1 || htmlAttr(labels[0], "for") != htmlAttr(boxes[0], "id") || !strings.Contains(htmlAttr(boxes[0], "aria-label"), "Show all") {
		t.Errorf("the card has %d checkboxes and %d labels of Show all, want one pair", len(boxes), len(labels))
	}
}

func TestALongReasonFoldsUnderShowAll(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	s.proposeNote("", longReasonNote)
	s.proposeNote("27", longReasonNote)
	checkFoldedReason(t, s.ana.call(get("", "/inbox?item=ask-1")).body)

	// The task page draws the reason whole, with no toggle.
	page := s.ana.call(get("", "/tasks/27"))
	page.has(t, http.StatusOK)
	doc := parsed(t, page.body)
	reasons := dataNodes(doc, "data-reason")
	boxes, labels := reasonToggles(doc)
	if len(reasons) != 1 || htmlText(reasons[0]) != longReason || len(boxes)+len(labels) != 0 || len(dataNodes(doc, "data-rest")) != 0 {
		t.Errorf("the task page draws %d reasons with %d toggles, want one whole reason and no toggle", len(reasons), len(boxes)+len(labels))
	}

	// A reason of exactly six rows shows whole, and one of seven rows folds.
	for _, tc := range []struct {
		name, reason string
		want         int
	}{{"six rows", "a\nb\nc\nd\ne\nf", 0}, {"seven rows", "a\nb\nc\nd\ne\nf\ng", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSettingsRig(t)
			s.proposeNote("", "Open the files host\n"+tc.reason)
			doc := parsed(t, s.ana.call(get("", "/inbox?item=ask-1")).body)
			boxes, labels := reasonToggles(doc)
			if rest := dataNodes(doc, "data-rest"); len(boxes) != tc.want || len(labels) != tc.want || len(rest) != tc.want {
				t.Errorf("%d checkboxes, %d labels and %d hidden parts, want %d of each", len(boxes), len(labels), len(rest), tc.want)
			}
		})
	}
}
