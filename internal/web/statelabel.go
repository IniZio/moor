package web

import (
	"unicode"

	"github.com/IniZio/moor/internal/domain"
)

// stateLabel is the state as the page says it: a task a person stopped is Stopped, and every other state its own name.
func stateLabel(t domain.Task, tl *timeline) string {
	if tl.stoppedByPerson() {
		return pills[domain.GroupCancelled].Word
	}
	return stateName(t.State)
}

func stateName(s domain.State) string {
	name := []rune(s.String())
	name[0] = unicode.ToUpper(name[0])
	return string(name)
}
