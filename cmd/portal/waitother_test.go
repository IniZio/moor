package main

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// A Prepare task of a machine no runner links is one only the machine's own placement can name: the real server reads
// its wait from machine.PlaceTaskOf on the room the linked machine stored.
func TestAQueuedPrepareTaskOfAMachineThatIsNotLinkedSaysItWaitsForThatMachine(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	m, away := enrol(t, p, "host-a"), enrol(t, p, "host-b")
	tasks, db := p.tasks()
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	eventually(t, "the room stored", hasRoom(t, db, m.id))
	mark := domain.Prepare{Machine: domain.RunnerID(away.id), Key: "k", Setup: "make setup"}
	if _, err := tasks.StartPrepare(t.Context(), domain.PrepareStart{ID: "p1", Repo: shopWeb, Commit: "c1", By: "Mia", Prompt: "p", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	reason, text, _ := waitingFor(t, p, "p1")
	if want := "Queued for host-b. This task prepares host-b, which is not linked."; reason != "other_machine" || text != want {
		t.Errorf("the Prepare task of host-b says %q, %q; want other_machine and %q", reason, text, want)
	}
	page := p.do(get("Mia", "/tasks/p1"))
	page.has(t, http.StatusOK)
	doc, err := html.Parse(strings.NewReader(page.body))
	if err != nil {
		t.Fatal(err)
	}
	head := htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "id") == "wait-head" })
	if len(head) != 1 || htmlWords(head[0]) != "This task prepares host-b, which is not linked." {
		t.Errorf("the task page names %d heads, %q; want the one sentence that it prepares host-b, which is not linked", len(head), htmlWords(firstOf(head)))
	}
}

func firstOf(ns []*html.Node) *html.Node {
	if len(ns) == 0 {
		return nil
	}
	return ns[0]
}
