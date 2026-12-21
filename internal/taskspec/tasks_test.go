package taskspec_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func listing(names ...string) string {
	return "name: Check\non:\n  workflow_dispatch: {}\npermissions:\n  tasks: [" + strings.Join(names, ", ") + "]\nprompt: Check it.\n"
}

func TestASaveRefusesAStartableNameThatIsNoSavedTask(t *testing.T) {
	s, m := fixture()
	mustSave(t, s, "tasks/map.yaml", 0, strings.Replace(specA, "name: Review", "name: Project map", 1))
	_, err := save(s, "tasks/check.yaml", 0, listing("Project mapp"))
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 1 {
		t.Fatalf("err = %v, want one problem", err)
	}
	p := invalid.Problems[0]
	if p.Line != 5 || !strings.Contains(p.Message, "Project mapp") || !strings.Contains(p.Message, "no saved task") || !strings.Contains(p.Message, "Project map") {
		t.Errorf("problem = %+v, want line 5 naming the unknown name and the saved ones", p)
	}
	if got := len(m.saved["tasks/check.yaml"]); got != 0 {
		t.Errorf("the refused text was kept as %d versions", got)
	}
}

func TestASaveKeepsANameThatIsASavedTask(t *testing.T) {
	s, _ := fixture()
	mustSave(t, s, "tasks/map.yaml", 0, strings.Replace(specA, "name: Review", "name: Project map", 1))
	mustSave(t, s, "tasks/check.yaml", 0, listing("Project map"))
}

func TestADeletedSavedTaskIsNoSavedTask(t *testing.T) {
	s, _ := fixture()
	mustSave(t, s, "tasks/map.yaml", 0, strings.Replace(specA, "name: Review", "name: Project map", 1))
	mustSave(t, s, "tasks/map.yaml", 1, "")
	if _, err := save(s, "tasks/check.yaml", 0, listing("Project map")); err == nil {
		t.Error("a name of a deleted saved task was kept")
	}
}

func TestCheckTasksSaysWhenNoTaskIsSavedYet(t *testing.T) {
	s, _ := fixture()
	err := s.CheckTasks(context.Background(), "tasks/check.yaml", listing("Project map"))
	if err == nil || !strings.Contains(err.Error(), "no saved task") {
		t.Errorf("err = %v, want a refusal that no saved task has the name", err)
	}
}

func TestATasksOwnSpecIsNotCheckedForStartableNames(t *testing.T) {
	s, _ := fixture()
	if err := s.CheckTasks(context.Background(), "task/t-1", listing("Project map")); err != nil {
		t.Errorf("err = %v, want none for a task's own spec", err)
	}
}
