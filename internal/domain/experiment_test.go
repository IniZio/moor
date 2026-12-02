package domain_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestArmOfSplitsTasksByWeightAndKeepsEachTasksArm(t *testing.T) {
	cases := []struct {
		name string
		arms []domain.Arm
		want map[string]float64
	}{
		{"even", []domain.Arm{{"claude", 50}, {"grok", 50}}, map[string]float64{"claude": 0.5, "grok": 0.5}},
		{"weighted", []domain.Arm{{"claude", 90}, {"grok", 10}}, map[string]float64{"claude": 0.9, "grok": 0.1}},
		{"three", []domain.Arm{{"a", 1}, {"b", 1}, {"c", 2}}, map[string]float64{"a": 0.25, "b": 0.25, "c": 0.5}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := shares(t, domain.Experiment{Name: "launcher", Field: domain.FieldHarness, Arms: c.arms})
			for arm, share := range c.want {
				if f := got[arm]; f < share-0.03 || f > share+0.03 {
					t.Errorf("arm %s took %.3f of tasks, want %.2f", arm, f, share)
				}
			}
		})
	}
}

// shares is the part of 4000 tasks each arm takes, failing when a task's arm changes between two reads.
func shares(t *testing.T, e domain.Experiment) map[string]float64 {
	t.Helper()
	const n = 4000
	got := map[string]float64{}
	for i := range n {
		id := domain.TaskID(fmt.Sprintf("t-%d", i))
		arm := e.ArmOf(id)
		if again := e.ArmOf(id); again != arm {
			t.Fatalf("task %s got %s then %s", id, arm, again)
		}
		got[arm] += 1.0 / n
	}
	return got
}

func TestHarnessForTakesTheExperimentsArmOverTheDefault(t *testing.T) {
	exp := domain.Experiment{Name: "launcher", Field: domain.FieldHarness, Arms: []domain.Arm{{"cursor", 1}, {"grok", 1}}}
	cases := []struct {
		name     string
		settings domain.Settings
		wantArm  bool
		want     string
	}{
		{"no settings", domain.Settings{}, false, domain.DefaultHarness},
		{"default named", domain.Settings{Harness: "opencode"}, false, "opencode"},
		{"experiment", domain.Settings{Harness: "opencode", Experiments: []domain.Experiment{exp}}, true, exp.ArmOf("t1")},
	}
	for _, c := range cases {
		h, arms := c.settings.HarnessFor("t1")
		if h != c.want || (arms["launcher"] == h) != c.wantArm {
			t.Errorf("%s: harness %q arms %v", c.name, h, arms)
		}
	}
}

func TestArmSumsCountEachArmInTheOrderItFirstRan(t *testing.T) {
	u := func(n int64) *domain.Usage { return &domain.Usage{Tokens: n} }
	rows := []domain.TryRow{
		{TryTask: domain.TryTask{Arm: "grok"}, Verdict: "pass", Usage: u(100), Minutes: 2},
		{TryTask: domain.TryTask{Arm: "claude"}, Verdict: "fail", Usage: u(300), Minutes: 4},
		{TryTask: domain.TryTask{Arm: "grok"}, Verdict: "done", Minutes: -1},
		{TryTask: domain.TryTask{Arm: "grok"}, Verdict: "pass", Usage: u(200), Minutes: 4},
	}
	want := []domain.ArmSum{{Arm: "grok", Runs: 3, Pass: 2, MeanTokens: 150, MeanMin: 3}, {Arm: "claude", Runs: 1, MeanTokens: 300, MeanMin: 4}}
	if got := domain.ArmSums(rows); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("sums %+v, want %+v", got, want)
	}
}

func TestSettingsRefuseAnExperimentThatCannotSplit(t *testing.T) {
	arms := []domain.Arm{{"claude", 50}, {"grok", 50}}
	cases := []struct {
		name string
		exps []domain.Experiment
	}{
		{"one arm", []domain.Experiment{{Name: "x", Field: "harness", Arms: arms[:1]}}},
		{"unknown field", []domain.Experiment{{Name: "x", Field: "model", Arms: arms}}},
		{"zero weight", []domain.Experiment{{Name: "x", Field: "harness", Arms: []domain.Arm{{"claude", 0}, {"grok", 1}}}}},
		{"same arm twice", []domain.Experiment{{Name: "x", Field: "harness", Arms: []domain.Arm{{"claude", 1}, {"claude", 1}}}}},
		{"two on one field", []domain.Experiment{{Name: "x", Field: "harness", Arms: arms}, {Name: "y", Field: "harness", Arms: arms}}},
		{"bad name", []domain.Experiment{{Name: "X Y", Field: "harness", Arms: arms}}},
	}
	for _, c := range cases {
		if err := (domain.Settings{Experiments: c.exps}).Validate(); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	if err := (domain.Settings{Experiments: []domain.Experiment{{Name: "x", Field: "harness", Arms: arms}}}).Validate(); err != nil {
		t.Errorf("a good experiment: %v", err)
	}
}
