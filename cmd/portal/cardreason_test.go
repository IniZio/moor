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
}
