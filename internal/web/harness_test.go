package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunPageShowsTheTasksHarness(t *testing.T) {
	task := taskIn("2", domain.Done)
	task.Harness = "cursor"
	s := &server{deps: Deps{Now: func() time.Time { return start.Add(4 * time.Minute) }}}
	var html strings.Builder
	if err := runLead(s.run(context.Background(), task, (&script{id: "2"}).setUp().rows), false).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "bar lead", html.String(), "cursor")
}
