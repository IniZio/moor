package settings_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestStoredIsTheTextASaveKeepsAsTheParserRendersIt(t *testing.T) {
	t.Parallel()
	f := newFixture(reversingSealer{})
	got, problems, err := f.svc.Stored("rule a x -")
	if err != nil || len(problems) > 0 || got != "rule a x -\n" {
		t.Fatalf("stored %q with problems %v and error %v, want the text as the parser renders it", got, problems, err)
	}
	saved, err := f.svc.Save(t.Context(), domain.SettingsSave{Text: "rule a x -", By: "Mia"})
	if err != nil || saved.Version.Text != got {
		t.Errorf("a save kept %q (%v), want what Stored gave: %q", saved.Version.Text, err, got)
	}
}

func TestStoredGivesTheProblemsThatARefusedSaveGivesAndKeepsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(reversingSealer{})
	got, problems, err := f.svc.Stored("rule a x -\nbad\nsecret token hunter2\n")
	want := []domain.SettingsProblem{{Line: 2, Message: "this line is bad"}, {Line: 3, Message: "a secret field"}}
	if err != nil || got != "" || len(problems) != 2 || problems[0] != want[0] || problems[1] != want[1] {
		t.Fatalf("stored %q with problems %v and error %v, want only the problems %v", got, problems, err, want)
	}
	if _, err := f.svc.Save(t.Context(), domain.SettingsSave{Text: "bad\n", By: "Mia"}); !errors.As(err, new(*domain.InvalidSettingsError)) {
		t.Errorf("a save of the same problems is %v", err)
	}
	if _, _, err := f.svc.Stored("repo not-a-repo"); err == nil {
		t.Error("a parser failure that is no problem of the text gave no error")
	}
	if v, err := f.svc.Current(t.Context()); err != nil || v.N != 0 {
		t.Errorf("Stored saved something: %+v %v", v, err)
	}
}
