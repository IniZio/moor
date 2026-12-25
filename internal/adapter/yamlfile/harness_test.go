package yamlfile_test

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

func TestASpecAndTheSettingsMayNameALauncher(t *testing.T) {
	spec, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "harness: cursor", "prompt: p"))
	if err != nil || spec.Harness != "cursor" {
		t.Fatalf("spec harness %q, %v", spec.Harness, err)
	}
	doc, err := yamlfile.ParseSettings(yml("harness: opencode", "credentials: {}"))
	if err != nil || doc.Settings().Harness != "opencode" {
		t.Fatalf("settings harness %q, %v", doc.Settings().Harness, err)
	}
	if none, err := yamlfile.ParseSettings(exampleSettings); err != nil || none.Settings().Harness != "" {
		t.Fatalf("the example names %q, %v", none.Settings().Harness, err)
	}
}

func TestASpecMayNameTheModelOfTheAgentItNames(t *testing.T) {
	spec, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "harness: cursor", "model: large-2", "prompt: p"))
	if err != nil || spec.Model != "large-2" {
		t.Fatalf("spec model %q, %v", spec.Model, err)
	}
	for name, lines := range map[string][]string{
		"no agent beside it": {"model: large-2"},
		"a flag":             {"harness: cursor", "model: --yolo"},
		"a space":            {"harness: cursor", "model: large 2"},
	} {
		if _, err := yamlfile.ParseTaskSpec(yml(append([]string{"name: a", "on:", "  workflow_dispatch:", "prompt: p"}, lines...)...)); err == nil {
			t.Errorf("%s: the spec was read", name)
		}
	}
}

func TestAnythingButALauncherNameIsRefusedWithItsLine(t *testing.T) {
	if _, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "harness: ../claude", "prompt: p")); err == nil {
		t.Error("a spec with a path as its harness was read")
	}
	if _, err := yamlfile.ParseSettings(yml("harness: Claude Code")); err == nil {
		t.Error("settings with a spaced harness were read")
	}
}
