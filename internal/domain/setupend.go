package domain

import (
	"encoding/json"
	"strings"
)

// SetupEnd is how the setup command of a Box last ended. Output is the command, then the tail of what it printed.
type SetupEnd struct {
	Worked bool
	Output string
}

// SetupEndOf reads from a task's rows how the setup of its Box name last ended, and false when no row says. A setup note
// names no Box, so it is of the Box whose start came last. A start that runs no setup leaves the last end standing.
func SetupEndOf(rows []EventRow, name BoxName) (SetupEnd, bool) {
	var end SetupEnd
	found, on := false, MainBox
	for _, r := range rows {
		if of, ok := startingBox(r); ok {
			on = of
			continue
		}
		var d NoteData
		if on != name || r.Kind != KindNote || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if phase, detail := NotePhase(d.Text); phase == PhaseSetup || phase == PhaseSetupFailed {
			end, found = SetupEnd{Worked: phase == PhaseSetup, Output: detail}, true
		}
	}
	return end, found
}

func startingBox(r EventRow) (BoxName, bool) {
	var d BoxData
	if r.Kind != KindBox || json.Unmarshal(r.Data, &d) != nil || d.State != BoxStarting {
		return "", false
	}
	name, err := ParseBoxName(d.Name)
	return name, err == nil
}

// SetupFailureLines is how many of the last lines of a failed setup the reason keeps.
const SetupFailureLines = 12

// ReasonSetupUnknown is why a Prepare task failed when no row says how its setup ended.
const ReasonSetupUnknown = "nobody knows if setup worked: the task ended with no record of how it went"

// SetupFailure is the reason a Prepare task fails with when its setup failed: the line, then the last lines of output.
func SetupFailure(output string) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	return PhaseSetupFailed + reasonBreak + strings.Join(lines[max(0, len(lines)-SetupFailureLines):], "\n")
}
