package machine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/machine"
)

func TestTheJoinLineNamesTheBinaryTheReleaseShips(t *testing.T) {
	text, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	recipe, _, _ := strings.Cut(strings.SplitN(string(text), "\nrunner-dist:", 2)[1], "\n\n")
	for _, want := range []string{"-o $$bin/" + machine.RunnerBinary + " ./cmd/runner", "-C $$bin " + machine.RunnerBinary} {
		if !strings.Contains(recipe, want) {
			t.Errorf("make runner-dist no longer builds and packs %q, which the join line runs as %q", want, machine.RunnerBinary)
		}
	}
}
