package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var lackDetail = domain.Lack{
	Repo:  domain.Repo{Host: "github.com", Path: "example-org/shop-web"},
	Areas: []domain.AreaAsk{{Area: domain.AreaChecks, Access: domain.AccessRead}, {Area: domain.AreaStatuses, Access: domain.AccessRead}},
}.Detail()

func lackTask(withNote bool) (domain.Task, []domain.EventRow) {
	s := (&script{id: "41"}).setUp()
	if withNote {
		s = s.note(sec(5), domain.PhaseGitHubAccess, lackDetail)
	}
	return domain.Task{
		ID: "41", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, State: domain.Running,
		Repos: []domain.TaskRepo{{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	}, s.rows
}

func TestATaskWhoseTokenWentWithoutCIResultsSaysSoOnItsPageAndInTaskRead(t *testing.T) {
	task, rows := lackTask(true)
	s := &server{deps: Deps{Now: func() time.Time { return start.Add(time.Hour) }}}
	v := s.run(context.Background(), task, rows)
	if v.Access.Lacks != lackDetail || !strings.HasPrefix(lackDetail, "CI results are not readable: the moor GitHub App on example-org lacks Checks: read and Commit statuses: read.") {
		t.Fatalf("access lacks %q", v.Access.Lacks)
	}
	var page strings.Builder
	if err := lockBox(v).Render(context.Background(), &page); err != nil {
		t.Fatal(err)
	}
	if text := sayings(page.String()); !strings.Contains(text, "GitHub access read") || !strings.Contains(text, lackDetail) {
		t.Errorf("the Details lack the sentence %q: %s", lackDetail, text)
	}
	head := "page: x\n" + v.Access.Lines()
	if !strings.Contains(head, "\nGitHub access: "+lackDetail+"\n") {
		t.Errorf("task_read lacks the GitHub access line about the lack: %s", head)
	}
}

func TestATaskWhoseTokenWentWithoutNothingHasNoLackRow(t *testing.T) {
	task, rows := lackTask(false)
	s := &server{deps: Deps{Now: func() time.Time { return start.Add(time.Hour) }}}
	v := s.run(context.Background(), task, rows)
	var page strings.Builder
	if err := lockBox(v).Render(context.Background(), &page); err != nil {
		t.Fatal(err)
	}
	head := v.Access.Lines()
	if v.Access.Lacks != "" || strings.Contains(page.String(), "not readable") || strings.Count(head, "GitHub access:") != 1 {
		t.Errorf("lacks %q, page %q, head %q: want no row about a lack", v.Access.Lacks, sayings(page.String()), head)
	}
}
