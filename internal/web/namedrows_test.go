package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type namedFake []domain.NamedTask

func (l namedFake) NamedTasks(context.Context, domain.TaskID) ([]domain.NamedTask, error) {
	return l, nil
}

func namedTwo() namedFake {
	return namedFake{
		{Number: 1, Title: "Fix the footer", NamedAt: start, DoneAt: start.Add(time.Hour), Result: "footer is sticky", Output: "https://github.com/acme/shop-web/pull/9"},
		{Number: 2, Title: "Tidy the header", NamedAt: start},
	}
}

func TestTheNamedTasksOfAThreadAreListedInOrderWithTheirStateResultAndLink(t *testing.T) {
	task := taskIn("41", domain.Waiting)
	task.InThread = true
	s := &server{deps: Deps{NamedList: namedTwo(), Now: func() time.Time { return start }}}
	v := s.run(context.Background(), task, nil)
	s.markNamed(context.Background(), &v, task)
	html := renderOf(t, namedList(v))
	wantIn(t, "named tasks", html, "Fix the footer", "Tidy the header", "Done", "Open", "footer is sticky", `href="https://github.com/acme/shop-web/pull/9"`)
	if strings.Index(html, "Fix the footer") > strings.Index(html, "Tidy the header") {
		t.Errorf("the tasks are not in number order:\n%s", html)
	}
	if n := strings.Count(html, "href="); n != 1 {
		t.Errorf("%d links, want one: the open task has none", n)
	}
}

func TestATaskWithNoNamedTasksShowsNothingNew(t *testing.T) {
	task := taskIn("41", domain.Waiting)
	for name, deps := range map[string]Deps{"no reader": {}, "an empty list": {NamedList: namedFake{}}} {
		deps.Now = func() time.Time { return start }
		s := &server{deps: deps}
		v := s.run(context.Background(), task, nil)
		s.markNamed(context.Background(), &v, task)
		if html := strings.TrimSpace(renderOf(t, namedList(v))); len(v.Named) != 0 || html != "" {
			t.Errorf("%s: %d rows, html %q, want none", name, len(v.Named), html)
		}
	}
}
