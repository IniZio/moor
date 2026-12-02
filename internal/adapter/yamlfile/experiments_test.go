package yamlfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheSettingsHoldExperimentsAndRenderThemBack(t *testing.T) {
	doc, _, err := yamlfile.ParseSettings(exampleSettings)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Experiment{{Name: "launcher", Field: "harness", Arms: []domain.Arm{{Value: "claude", Weight: 50}, {Value: "grok", Weight: 50}}}}
	if got := doc.Settings().Experiments; !reflect.DeepEqual(got, want) {
		t.Fatalf("experiments %+v", got)
	}
	out, err := yamlfile.RenderSettings(domain.Settings{Experiments: want})
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := yamlfile.ParseSettings(out)
	if err != nil || !reflect.DeepEqual(again.Settings().Experiments, want) {
		t.Fatalf("rendered %q read back as %+v, %v", out, again.Settings().Experiments, err)
	}
}

func TestTheSettingsHoldTheHeldOutSet(t *testing.T) {
	doc, _, err := yamlfile.ParseSettings(exampleSettings)
	if err != nil {
		t.Fatal(err)
	}
	h := doc.Settings().HeldOut
	if h.RecentRuns() != 2 || !reflect.DeepEqual(h.Cases, []domain.HeldOutCase{{Spec: "Dependency check", Input: "example-org/pilot-example"}}) {
		t.Fatalf("held out %+v", h)
	}
	out, err := yamlfile.RenderSettings(domain.Settings{HeldOut: h})
	if err != nil {
		t.Fatal(err)
	}
	if again, _, err := yamlfile.ParseSettings(out); err != nil || !reflect.DeepEqual(again.Settings().HeldOut, h) {
		t.Fatalf("rendered %q read back as %+v, %v", out, again.Settings().HeldOut, err)
	}
	for _, bad := range []string{"held_out: {recent: many}\n", "held_out: {recent: 99}\n", "held_out: {cases: [{spec: a}]}\n"} {
		if _, _, err := yamlfile.ParseSettings([]byte(bad)); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if none, _, _ := yamlfile.ParseSettings([]byte("credentials: {}\n")); none.Settings().HeldOut.RecentRuns() != domain.DefaultHeldOutRecent {
		t.Error("settings with no held_out take no recent runs")
	}
}

func TestABadExperimentIsRefusedWithItsLine(t *testing.T) {
	cases := []struct{ name, text, line string }{
		{"weight not a number", "experiments:\n  x:\n    field: harness\n    arms: {claude: half, grok: 50}\n", "line 4"},
		{"no arms", "experiments:\n  x:\n    field: harness\n", "line 3"},
		{"unknown key", "experiments:\n  x:\n    field: harness\n    arms: {a: 1, b: 1}\n    who: [team]\n", "line 5"},
	}
	for _, c := range cases {
		_, _, err := yamlfile.ParseSettings([]byte(c.text))
		if err == nil || !strings.Contains(err.Error(), c.line) {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.line)
		}
	}
	if _, _, err := yamlfile.ParseSettings([]byte("experiments:\n  x:\n    field: model\n    arms: {a: 1, b: 1}\n")); err == nil {
		t.Error("an experiment on a field no start reads was kept")
	}
}
