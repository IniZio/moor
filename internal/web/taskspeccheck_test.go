package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// liveTable is a specTable that lists its saved specs as live, so a check can see which saved tasks there are.
type liveTable struct{ *specTable }

func (m liveTable) LiveTaskSpecs(context.Context) ([]domain.StoredSpec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.StoredSpec
	for f, vs := range m.saved {
		out = append(out, domain.StoredSpec{File: f, SettingsVersion: vs[len(vs)-1]})
	}
	return out, nil
}

// startsParser reads the name line and the permissions.tasks list of a spec.
type startsParser struct{ badLineParser }

func (startsParser) Parse(text string) (domain.TaskSpec, error) {
	spec := domain.TaskSpec{Name: domain.SpecName(keyLine(text, "name"))}
	for _, l := range strings.Split(text, "\n") {
		if list, ok := strings.CutPrefix(strings.TrimSpace(l), "tasks: ["); ok {
			for _, n := range strings.Split(strings.TrimSuffix(list, "]"), ",") {
				spec.Tasks = append(spec.Tasks, domain.SpecName(strings.TrimSpace(n)))
			}
		}
	}
	return spec, nil
}

func starting(names string) string {
	return "name: Check\npermissions:\n  tasks: [" + names + "]\nprompt: Check it.\n"
}

func TestCheckOfASavedTaskRefusesAStartableNameThatIsNoSavedTask(t *testing.T) {
	table := newTable()
	table.saved["tasks/map.yaml"] = []domain.SettingsVersion{{N: 1, Text: "name: Project map\nprompt: Map it.\n"}}
	s := &server{deps: Deps{TaskSpecs: taskspec.New(liveTable{table}, startsParser{}, fixedClock{})}}
	r := chi.NewRouter()
	s.taskSpecRoutes(r)
	check := func(names string) []jsonProblem {
		t.Helper()
		w := call(r, http.MethodPost, "/api/task-specs/check/check", url.Values{"base": {"0"}, "text": {starting(names)}})
		var got struct{ Errors []jsonProblem }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("check of %s: %d %s", names, w.Code, w.Body)
		}
		return got.Errors
	}
	got := check("No such task")
	if len(got) != 1 || got[0].Line != 3 || !strings.Contains(got[0].Message, "No such task") {
		t.Errorf("check of an unknown name = %+v, want one problem on line 3 naming it", got)
	}
	if got := check("Project map"); len(got) != 0 {
		t.Errorf("check of a saved task's name = %+v, want none", got)
	}
}
