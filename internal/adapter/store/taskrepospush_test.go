package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskRepoKeepsItsPushRulesInTheRow(t *testing.T) {
	t.Parallel()
	repos := []domain.TaskRepo{{
		Repo: domain.Repo{Host: "github.com", Path: "oursky/os-agent"}, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush},
		Pushes: []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"docs/**"}}, {Branches: []string{"wiki"}}}, RuleOnly: true,
	}}
	b, err := json.Marshal(rowReposOf(repos))
	if err != nil {
		t.Fatal(err)
	}
	got, err := taskReposOf(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, repos) {
		t.Fatalf("read back %+v, want %+v", got, repos)
	}
}

func TestARowWrittenBeforePushRulesStillReads(t *testing.T) {
	t.Parallel()
	got, err := taskReposOf([]byte(`[{"host":"github.com","path":"oursky/os-agent","actions":["read","push"],"default_paths":["docs/**"]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Pushes) != 0 || got[0].RuleOnly || len(got[0].DefaultPaths) != 1 {
		t.Fatalf("got %+v", got)
	}
}
