package yamlfile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestASpecListsTheSavedTasksItsRunsMayStart(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  tasks:", "    - Project map", "    - Other task", "prompt: p"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.SpecName{"Project map", "Other task"}; !slices.Equal(got.Tasks, want) {
		t.Errorf("tasks = %q, want %q", got.Tasks, want)
	}
}

func TestASpecWithoutTasksMayStartNone(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "permissions:", "  forge:", "    \".\": [read]", "prompt: p"))
	if err != nil || len(got.Tasks) != 0 {
		t.Errorf("tasks = %q, err = %v, want none", got.Tasks, err)
	}
}

func TestPermissionsTasksTakesNamesAloneEachOnce(t *testing.T) {
	for name, tasks := range map[string][]string{
		"an inlined task":   {"    - name: Map one need", "      prompt: x"},
		"a map":             {"    Project map: {}"},
		"a name twice":      {"    - Project map", "    - Project map"},
		"a name of no text": {"    - 4"},
		"a blank name":      {"    - \"\""},
	} {
		lines := append([]string{"name: a", "on:", "  workflow_dispatch:", "permissions:", "  tasks:"}, tasks...)
		_, err := yamlfile.ParseTaskSpec(yml(append(lines, "prompt: p")...))
		if err == nil || !strings.Contains(err.Error(), "permissions.tasks") {
			t.Errorf("%s: err = %v, want a refusal naming permissions.tasks", name, err)
		}
	}
}
