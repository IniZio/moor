package domain

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrBadModel is a model name no agent could take.
var ErrBadModel = errors.New("bad model")

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`)

// ParseModel checks a model name: 1 to 100 of letters, digits and . _ : / @ [ ] -, starting with a letter or digit.
// Whether the agent has a model of that name is for the agent to say.
func ParseModel(s string) (string, error) {
	if !modelName.MatchString(s) {
		return "", fmt.Errorf("%w: %q is not a model name: 1 to 100 letters, digits and . _ : / @ [ ] -", ErrBadModel, s)
	}
	return s, nil
}
