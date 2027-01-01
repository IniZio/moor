package domain

import (
	"encoding/json"
	"fmt"
)

// The rows of a change of hands on a task's screen: a person took it over, or handed it back.
const (
	KindScreenTaken    EventKind = "screen.taken"
	KindScreenReturned EventKind = "screen.returned"
)

// ScreenData is who took over or handed back the screen, and of which Box.
type ScreenData struct {
	By  Person  `json:"by"`
	Box BoxName `json:"box"`
	Why string  `json:"why,omitempty"`
}

// ScreenHeld is who holds the task's screen, whichever Box, as its newest change of hands says.
func ScreenHeld(rows []EventRow) (ScreenData, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if k := rows[i].Kind; k == KindScreenReturned {
			return ScreenData{}, false
		} else if k == KindScreenTaken {
			var d ScreenData
			return d, json.Unmarshal(rows[i].Data, &d) == nil
		}
	}
	return ScreenData{}, false
}

// ScreenOpening opens the lines moor types at a change of hands, which start with a person's name.
const ScreenOpening = "moor: screen: "

// screenLines are the lines moor types to the agent at each change of hands: the person's name, then the Box's.
var screenLines = map[EventKind]string{
	KindScreenTaken:    "%[1]s took over the screen of Box %[2]s. Leave the desktop, the browser and the phone alone until moor says %[1]s handed it back; work on files meanwhile.",
	KindScreenReturned: "%[1]s handed back the screen of Box %[2]s. The page or the phone may have changed: look again before you act.",
}

// ScreenLine is the line moor types to the agent when name took over or handed back, by kind, the screen of Box box.
func ScreenLine(kind EventKind, name string, box BoxName) string {
	return ScreenOpening + fmt.Sprintf(screenLines[kind], name, box)
}
