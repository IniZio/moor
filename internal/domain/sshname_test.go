package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnSSHNameIsATaskAndOneOfItsBoxesOrAHeldBox(t *testing.T) {
	for name, want := range map[string]domain.SSHName{
		"t12.moor":       {Task: "12", Box: domain.MainBox},
		"t12":            {Task: "12", Box: domain.MainBox},
		"t2571-web.moor": {Task: "2571", Box: "web"},
		"t7-main.moor":   {Task: "7", Box: domain.MainBox},
		"api.moor":       {Box: "api"},
		"web":            {Box: "web"},
		"tx.moor":        {Box: "tx"},
		"t-1.moor":       {Box: "t-1"},
		"team-2.moor":    {Box: "team-2"},
	} {
		got, ok := domain.ParseSSHName(name)
		if !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", name, got, ok, want)
		}
	}
	for _, name := range []string{"", ".moor", "12.moor", "t12-.moor", "t12-Web!.moor", "t12.example.com", "T12.moor", "t0.moor", "t012-web.moor", "desk.moor"} {
		if got, ok := domain.ParseSSHName(name); ok {
			t.Errorf("%s read as %+v", name, got)
		}
	}
}

func TestAHeldBoxMayNotBeNamedAsATasksSSHName(t *testing.T) {
	for _, name := range []string{"t12", "t12-web", "t0", "t7-"} {
		if _, err := domain.HeldBoxName(name); !errors.Is(err, domain.ErrTaskSSHName) {
			t.Errorf("%s: %v, want the task ssh name refusal", name, err)
		}
	}
	if got := domain.ErrTaskSSHName.Error(); got != "A Box name may not be t and a number, as t12 or t12-web, since ssh reads that as a task's Box." {
		t.Errorf("the refusal reads %q", got)
	}
	for _, name := range []string{"api", "tx", "t-1", "team", "main"} {
		if got, err := domain.HeldBoxName(name); err != nil || string(got) != name {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := domain.HeldBoxName("Api"); !errors.Is(err, domain.ErrBadBoxName) {
		t.Errorf("Api: %v, want a bad Box name", err)
	}
}
