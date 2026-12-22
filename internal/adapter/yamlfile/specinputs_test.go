package yamlfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestASavedTaskReadsTheTypeAndOptionsOfItsInputsWithGitHubsKeys(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml(
		"name: Deploy",
		"on:",
		"  workflow_dispatch:",
		"    inputs:",
		"      env:",
		"        type: choice",
		"        options: [staging, production]",
		"        default: staging",
		"      dry_run:",
		"        type: boolean",
		"        default: true",
		"      shards:",
		"        type: number",
		"prompt: Deploy to ${{ inputs.env }}.",
	))
	staging, yes := "staging", "true"
	want := []domain.Input{
		{Name: "env", Type: domain.InputChoice, Options: []string{"staging", "production"}, Default: &staging},
		{Name: "dry_run", Type: domain.InputBoolean, Default: &yes},
		{Name: "shards", Type: domain.InputNumber},
	}
	if err != nil || !reflect.DeepEqual(got.On.WorkflowDispatch.Inputs, want) {
		t.Fatalf("got %+v, %v", got.On.WorkflowDispatch, err)
	}
}

func TestAnInputThatNoStartCouldGiveIsRefusedAtItsLine(t *testing.T) {
	head := "name: a\non:\n  workflow_dispatch:\n    inputs:\n      env:\n"
	for _, c := range []struct{ name, in, want string }{
		{"unknown type", head + "        type: environment\nprompt: p\n", "string, choice, boolean and number"},
		{"choice with no options", head + "        type: choice\nprompt: p\n", "is a choice with no options"},
		{"default outside options", head + "        type: choice\n        options: [staging]\n        default: qa\nprompt: p\n", `"qa" is not one of "staging"`},
		{"options not a list", head + "        type: choice\n        options: staging\nprompt: p\n", "options must be a list"},
	} {
		_, err := yamlfile.ParseTaskSpec([]byte(c.in))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "line ") {
			t.Errorf("%s: err = %v, want a line that names %q", c.name, err, c.want)
		}
	}
}
