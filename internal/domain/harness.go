package domain

import (
	"errors"
	"fmt"
	"regexp"
)

// DefaultHarness is the launcher a task runs when neither it nor the settings name one.
const DefaultHarness = "claude"

// ErrBadHarness is a launcher name the desk image could not hold.
var ErrBadHarness = errors.New("bad agent")

var harnessName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ParseHarness checks a launcher name: 1 to 32 of a-z, 0-9 and -, starting with a letter or digit.
func ParseHarness(s string) (string, error) {
	if !harnessName.MatchString(s) {
		return "", fmt.Errorf("%w: %q is not an agent name: 1 to 32 of a-z, 0-9 and -", ErrBadHarness, s)
	}
	return s, nil
}
