package main

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

// preparedAs stores a Prepare task of shop-web that by started, with the thread task asked in its mark when it is not
// empty, as the warm service starts one.
func (r *linkRig) preparedAs(t *testing.T, by domain.Person, asked domain.TaskID) domain.TaskID {
	t.Helper()
	ctx := context.Background()
	svc, db := r.tasks()
	id, err := db.NextTaskID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mark := domain.Prepare{Machine: "build-1", Key: "k-" + string(id), Setup: "make setup", Asked: asked}
	if asked != "" {
		mark.Apply = 9
	}
	if _, err := svc.StartPrepare(ctx, domain.PrepareStart{ID: id, Repo: shopWeb, Commit: "c1", By: by, Prompt: "Prepare it", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	return id
}

// detailRows is each labelled row of the page's facts and details, its label to its words and the link it holds.
func detailRows(t *testing.T, body string) (words, links map[string]string) {
	t.Helper()
	words, links = map[string]string{}, map[string]string{}
	for _, row := range htmlFind(parsed(t, body), func(n *html.Node) bool { return hasClass(n, "mo-detail-row") }) {
		dt := htmlFind(row, func(n *html.Node) bool { return n.Data == "dt" })
		dd := htmlFind(row, func(n *html.Node) bool { return n.Data == "dd" })
		if len(dt) != 1 || len(dd) != 1 {
			continue
		}
		label := htmlWords(dt[0])
		words[label] = htmlWords(dd[0])
		if a := htmlFind(dd[0], func(n *html.Node) bool { return n.Data == "a" }); len(a) > 0 {
			links[label] = htmlAttr(a[0], "href")
		}
	}
	return words, links
}

// prepareStarted is a Prepare's starter and mark, and the words its page must give them.
type prepareStarted struct {
	name                     string
	by                       domain.Person
	asked                    domain.TaskID
	startedBy, started, link string
	source                   string
}

// check reads the page of a Prepare that c's starter started.
func (c prepareStarted) check(t *testing.T, r *linkRig) {
	t.Helper()
	body := r.runPage(string(r.preparedAs(t, c.by, c.asked)))
	words, links := detailRows(t, body)
	if by := words["Started by"]; !strings.HasPrefix(by, c.startedBy+" · ") {
		t.Errorf("%s: Started by reads %q, want it to start with %q", c.name, by, c.startedBy)
	}
	if words["Started"] != c.started || links["Started"] != c.link {
		t.Errorf("%s: Started reads %q linked to %q, want %q linked to %q", c.name, words["Started"], links["Started"], c.started, c.link)
	}
	page := htmlWords(parsed(t, body))
	if !strings.Contains(page, c.source) {
		t.Errorf("%s: the page has no line %q", c.name, c.source)
	}
	for _, wrong := range []string{"from a prompt", "typed by", "setup event", domain.EventStarterPrefix} {
		if strings.Contains(page, wrong) {
			t.Errorf("%s: the page says %q", c.name, wrong)
		}
	}
}

// A Prepare's page says who started it and by what act: the person who pressed Apply in a thread, with the thread's
// task linked; the person who pressed Prepare now; or moor on its own. None reads as a prompt someone typed.
func TestAPreparesPageSaysWhoStartedItAndByWhatAct(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	thread := string(r.id)
	for _, c := range []prepareStarted{
		{"an Apply in a thread", "Mia", r.id, "Mia", "Apply in task #" + thread, "/tasks/" + thread, "Prepare · Apply by Mia in task #" + thread},
		{"Prepare now", "Mia", "", "Mia", "Prepare now", "", "Prepare · Prepare now by Mia"},
		{"moor on its own", warm.Preparer, "", "moor", "no ready state for the setup line", "", "Prepare · started by moor"},
	} {
		c.check(t, r)
	}
}
