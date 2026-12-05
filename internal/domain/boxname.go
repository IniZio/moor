package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// BoxName names one of a task's Boxes. Only ParseBoxName makes one. MainBox is the Box a task's shell commands start.
type BoxName string

const MainBox BoxName = "main"

// MaxBoxes is how many Boxes one task may have, stopped ones included, since they keep their volumes.
const MaxBoxes = 4

var (
	ErrBadBoxName    = errors.New("bad Box name")
	boxNamePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)
	reservedBoxNames = []string{"desk", "relay", "proxy", "localhost"}
)

// BoxLimitRefusal is the four lines a start of Box name meets when the task already has MaxBoxes, named in have.
func BoxLimitRefusal(name BoxName, have []BoxName) string {
	names := make([]string, len(have))
	for i, n := range have {
		names[i] = string(n)
	}
	return fmt.Sprintf("moor refused box_start %s\n"+
		"box %s: this task already has %d Boxes (%s), stopped ones included, so it cannot make another\n"+
		"Narrowest line: none, %d Boxes is the most one task may have\n"+
		"Use one of them: box_start NAME starts a stopped one with its files\n", name, name, MaxBoxes, strings.Join(names, ", "), MaxBoxes)
}

// ParseBoxName reads a Box name from a row, a link message or the agent. Empty is MainBox, as rows and messages from
// before named Boxes carry it. A name the task's other parts answer to on its network is refused.
func ParseBoxName(s string) (BoxName, error) {
	switch {
	case s == "":
		return MainBox, nil
	case !boxNamePattern.MatchString(s):
		return "", fmt.Errorf("%w: %q is not a lower-case letter then up to 19 of a-z, 0-9 and -", ErrBadBoxName, s)
	case slices.Contains(reservedBoxNames, s):
		return "", fmt.Errorf("%w: %q is taken by a part of the task", ErrBadBoxName, s)
	}
	return BoxName(s), nil
}

// Field is the name as rows and link messages write it: empty for MainBox, so a reader before named Boxes sees no new field.
func (n BoxName) Field() string {
	if n == MainBox {
		return ""
	}
	return string(n)
}

// Part is the part name of the Box's container: box for MainBox, box-NAME for the others.
func (n BoxName) Part() string {
	if n == MainBox {
		return "box"
	}
	return "box-" + string(n)
}

// BoxOfPart reads a part name back to its Box. It is false for a part that is no Box.
func BoxOfPart(part string) (BoxName, bool) {
	if part == "box" {
		return MainBox, true
	}
	rest, ok := strings.CutPrefix(part, "box-")
	if !ok || rest == "" || rest == string(MainBox) {
		return "", false
	}
	n, err := ParseBoxName(rest)
	return n, err == nil
}
