package domain

import (
	"errors"
	"regexp"
	"strings"
)

// ErrTaskSSHName refuses a held Box a name that ssh would read as a task's Box.
var ErrTaskSSHName = errors.New("A Box name may not be t and a number, as t12 or t12-web, since ssh reads that as a task's Box.") //nolint:staticcheck // a person reads it whole

// SSHName is the Box a name before .moor enters: Box of task Task, or with no Task the signed-in person's held Box Box.
type SSHName struct {
	Task TaskID
	Box  BoxName
}

var (
	taskSSHShape = regexp.MustCompile(`^t[0-9]+(?:-|$)`)
	taskSSHName  = regexp.MustCompile(`^t([1-9][0-9]*)(?:-(.+))?$`)
)

// ParseSSHName reads t<task>, the task's first Box, t<task>-<box>, or the name of a held Box, with or without .moor
// after it. A name shaped as a task's is never a held Box's, which HeldBoxName keeps so.
func ParseSSHName(name string) (SSHName, bool) {
	n := strings.TrimSuffix(name, ".moor")
	if !taskSSHShape.MatchString(n) {
		box, err := ParseBoxName(n)
		return SSHName{Box: box}, n != "" && err == nil
	}
	m := taskSSHName.FindStringSubmatch(n)
	if m == nil {
		return SSHName{}, false
	}
	box, err := ParseBoxName(m[2])
	if err != nil {
		return SSHName{}, false
	}
	return SSHName{Task: TaskID(m[1]), Box: box}, true
}

// HeldBoxName reads the name a person gives a held Box, refusing one that ssh would read as a task's Box.
func HeldBoxName(s string) (BoxName, error) {
	n, err := ParseBoxName(s)
	if err != nil {
		return "", err
	}
	if got, ok := ParseSSHName(s); !ok || got.Task != "" {
		return "", ErrTaskSSHName
	}
	return n, nil
}
