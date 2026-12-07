package web

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

type watchPick struct {
	Scope, Name string
	On          bool
}

func (p watchPick) noun() string {
	if strings.HasPrefix(p.Scope, "spec:") {
		return "this saved task"
	}
	return p.Name
}

func (p watchPick) label() string {
	if p.On {
		return "Stop watching " + p.noun()
	}
	return "Watch " + p.noun()
}

func (p watchPick) vals(view string) string {
	level := "all"
	if p.On {
		level = "participating"
	}
	b, _ := json.Marshal(map[string]string{"scope": p.Scope, "label": p.Name, "level": level, "view": view})
	return string(b)
}

func stopVals(scope, name string) string {
	b, _ := json.Marshal(map[string]string{"scope": scope, "label": name, "level": "participating"})
	return string(b)
}

func (s *server) watchPickFor(ctx context.Context, scope, name string) *watchPick {
	if s.deps.Notify == nil {
		return nil
	}
	all, err := s.deps.Notify.Watches(ctx)
	if err != nil {
		return nil
	}
	return &watchPick{Scope: scope, Name: name, On: all[personOf(ctx)][scope]}
}

type watchRow struct {
	Scope, Name, What string
	Mono              bool
}

type watchingView struct {
	Page page
	Rows []watchRow
	Push bool
}

func watchRows(w domain.Watches) []watchRow {
	var rows []watchRow
	for scope := range w {
		switch {
		case strings.HasPrefix(scope, "spec:"):
			rows = append(rows, watchRow{Scope: scope, Name: strings.TrimPrefix(scope, "spec:"), What: "Saved task"})
		case strings.HasPrefix(scope, "repo:"):
			_, path, _ := strings.Cut(strings.TrimPrefix(scope, "repo:"), "/")
			rows = append(rows, watchRow{Scope: scope, Name: cmp.Or(path, scope), What: "Repository", Mono: true})
		}
	}
	slices.SortFunc(rows, func(a, b watchRow) int {
		return cmp.Or(strings.Compare(b.What, a.What), strings.Compare(a.Name, b.Name))
	})
	return rows
}

// watchesOf is what the person watches. Without a Notify, or when it cannot be read, it is nothing.
func (s *server) watchesOf(ctx context.Context) domain.Watches {
	if s.deps.Notify == nil {
		return nil
	}
	all, _ := s.deps.Notify.Watches(ctx)
	return all[personOf(ctx)]
}

func (s *server) watchingPage(w http.ResponseWriter, r *http.Request) {
	v := watchingView{Page: s.pageData(r), Rows: watchRows(s.watchesOf(r.Context())), Push: s.deps.Push != nil}
	render(w, r, http.StatusOK, watchingScreen(v))
}
