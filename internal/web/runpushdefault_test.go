package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheRunAPIGivesARepositorysPushDefaultGrant(t *testing.T) {
	task := perRepoTask()
	task.Repos[1].Actions = []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	task.Repos[1].DefaultPaths = []string{"repos/*/project-map/**"}
	body, err := json.Marshal(jsonRepositoriesOf(task, perRepoRows()))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); !strings.Contains(got, `"repository":"github.com/example-org/handbook","actions":["read","push"],"push_default":["repos/*/project-map/**"]`) {
		t.Errorf("the repositories are %s, want handbook's push_default grant", got)
	}
	if got := string(body); strings.Count(got, "push_default") != 1 {
		t.Errorf("the repositories are %s, want push_default only on the repository granted it", got)
	}
}
