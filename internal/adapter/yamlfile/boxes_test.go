package yamlfile_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

func TestASavedTaskReadsHowManyBoxesItHoldsAndLeavesZeroWhenItSaysNothing(t *testing.T) {
	got, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "boxes: 2", "prompt: p"))
	if err != nil || got.Boxes != 2 {
		t.Fatalf("boxes: 2 read as %d, %v", got.Boxes, err)
	}
	got, err = yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "prompt: p"))
	if err != nil || got.Boxes != 0 {
		t.Fatalf("no boxes key read as %d, %v", got.Boxes, err)
	}
}

func TestASavedTaskRefusesBoxesThatIsNotAWholeNumberFromOneToFour(t *testing.T) {
	for _, value := range []string{"0", "5", "-1", "many", "1.5"} {
		_, err := yamlfile.ParseTaskSpec(yml("name: a", "on:", "  workflow_dispatch:", "boxes: "+value, "prompt: p"))
		var pe yamlfile.ParseErrors
		if !errors.As(err, &pe) || len(pe) == 0 {
			t.Errorf("boxes: %s: err = %v", value, err)
			continue
		}
		if pe[0].Line != 4 || !strings.Contains(pe[0].Msg, "boxes") || !strings.Contains(pe[0].Msg, "1 to 4") {
			t.Errorf("boxes: %s: line %d %q, want line 4 naming boxes and 1 to 4", value, pe[0].Line, pe[0].Msg)
		}
	}
}
