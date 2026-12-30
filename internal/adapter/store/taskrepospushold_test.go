package store

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// oldRow is a task repository row as a portal of an earlier release reads it, before push rules.
type oldRow struct {
	Path    string   `json:"path"`
	Actions []string `json:"actions"`
}

func TestARulesOnlyGrantIsNoPushToAReaderThatKnowsNoRules(t *testing.T) {
	t.Parallel()
	started := domain.Repo{Host: "github.com", Path: "oursky/os-agent"}
	only, err := domain.ResolveGrants([]domain.ForgeGrant{{
		Here: true, Actions: []domain.ForgeAction{domain.ForgeRead},
		Pushes: []domain.PushRule{{Branches: []string{"docs"}, Paths: []string{"notes/**"}}},
	}}, started)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(rowReposOf(only))
	if err != nil {
		t.Fatal(err)
	}
	var old []oldRow
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	if len(old) != 1 || slices.Contains(old[0].Actions, "push") {
		t.Fatalf("an earlier reader reads %+v, want no push", old)
	}
	back, err := taskReposOf(b)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(back[0].Actions, domain.ForgePush) || !back[0].RuleOnly {
		t.Fatalf("this release reads %+v back, want the push its rule gives", back[0])
	}
}
