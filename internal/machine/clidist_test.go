package machine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestTheCommandTarballIsNamedAsMakeCliDistPacksIt(t *testing.T) {
	text, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(text), "\ncli-dist:")
	if !found {
		t.Fatal("the Makefile has no cli-dist target")
	}
	recipe, _, _ := strings.Cut(after, "\n\n")
	want := "dist/runner/" + wire.CLIAsset("$(VERSION)", "$$os", "$$arch")
	if !strings.Contains(recipe, want) {
		t.Errorf("make cli-dist does not pack %q, which the install script downloads as wire.CLIAsset names it", want)
	}
	for _, target := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "CGO_ENABLED=0"} {
		if !strings.Contains(recipe, target) {
			t.Errorf("make cli-dist lacks %q", target)
		}
	}
}
