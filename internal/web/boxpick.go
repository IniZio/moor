package web

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// boxShellState is how the Box tab tells one state of a Box: its word beside the Box's name, and why there is no
// shell in it, empty for a Box that runs.
type boxShellState struct{ word, noShell string }

// boxWakes is what wakes an asleep Box. The Box tab says it after the Box's name, the Boxes list alone.
const boxWakes = "A message to its task wakes it"

var boxShellStates = map[domain.BoxState]boxShellState{
	domain.BoxStarting: {"starting", "Box %s is starting"},
	domain.BoxReady:    {"running", ""},
	domain.BoxStopped:  {"closed", "Box %s closed"},
	domain.BoxAsleep:   {"asleep", "Box %s is asleep. " + boxWakes},
	domain.BoxQueued:   {"waiting", "Box %s waits for a free slot of its host and starts by itself once it has one"},
	domain.BoxFailed:   {"failed", "Box %s failed to start"},
}

// unknownBox says the Box the address asks for is not one of the task's, empty when it is or it asks for none.
func (v runView) unknownBox() string {
	if v.AskedBox == "" || len(v.ShellBoxes) == 0 || slices.ContainsFunc(v.ShellBoxes, func(b domain.NamedBox) bool { return string(b.Name) == v.AskedBox }) {
		return ""
	}
	return "This task has no Box " + v.AskedBox + "."
}

// boxGlyph is the glyph before the name of a Box that does not run, empty for one that does.
func boxGlyph(b domain.NamedBox) string {
	return map[domain.BoxState]string{domain.BoxStarting: "dots", domain.BoxFailed: "circle-x", domain.BoxStopped: "close", domain.BoxAsleep: "pause", domain.BoxQueued: "dots"}[b.State]
}

// boxSentence is what the Box well says of b before a shell opens in it: why there is none, or what the shell is. any
// is false for a task that has no Box yet.
func boxSentence(b domain.NamedBox, any bool) string {
	if !any {
		return "The agent has not started a Box yet."
	}
	if why := noShell(b); why != "" {
		return strings.TrimRight(why, ".") + "."
	}
	return "A shell of your own. It ends when you leave this page."
}

// noShell says why there is no shell in b, empty while it runs.
func noShell(b domain.NamedBox) string {
	why := boxShellStates[b.State].noShell
	switch {
	case why == "":
		return ""
	case b.State == domain.BoxFailed && b.Detail != "":
		return fmt.Sprintf(why, b.Name) + ": " + b.Detail
	}
	return fmt.Sprintf(why, b.Name)
}

// shellRefusal says why a person gets no shell in the Box name of a task with boxes, empty when it runs.
func shellRefusal(boxes []domain.NamedBox, name domain.BoxName) string {
	i := slices.IndexFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name })
	if i < 0 {
		return fmt.Sprintf("this task has no Box %s", name)
	}
	return noShell(boxes[i])
}

// pickedBox is the Box the Box tab shows: the one the address asks for, else main while it runs, else the first that
// runs, else the first the agent started. It is false for a task that has no Box yet.
func (v runView) pickedBox() (domain.NamedBox, bool) {
	bs := v.ShellBoxes
	for _, ok := range []func(domain.NamedBox) bool{
		func(b domain.NamedBox) bool { return v.AskedBox != "" && string(b.Name) == v.AskedBox },
		func(b domain.NamedBox) bool { return b.Name == domain.MainBox && b.State == domain.BoxReady },
		func(b domain.NamedBox) bool { return b.State == domain.BoxReady },
		func(domain.NamedBox) bool { return true },
	} {
		if i := slices.IndexFunc(bs, ok); i >= 0 {
			return bs[i], true
		}
	}
	return domain.NamedBox{}, false
}

func boxHref(id string, name domain.BoxName) string {
	return "/tasks/" + id + "/" + partBox + "?" + url.Values{"box": {string(name)}}.Encode()
}
