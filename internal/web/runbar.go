package web

import (
	"path"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// barFacts is the line of small facts after the state in the top bar: the task number, the agent, whose key it ran on
// and how long it took. The repository is in the crumb and who started it is in Activity.
func barFacts(v runView) string {
	f := v.Facts
	var out []string
	draft := ""
	if v.Row.Draft != "" {
		draft = "draft of " + v.Row.Draft
	}
	for _, b := range []string{"#" + v.Row.ID, f.Harness, f.Key, f.Dur, draft} {
		if b != "" {
			out = append(out, b)
		}
	}
	return strings.Join(out, " · ")
}

// runTrail is the crumb above the task's title: the Tasks list, then the repository it ran on by its short name.
func runTrail(v runView) []navLink {
	trail := []navLink{{Href: "/tasks", Label: "Tasks"}}
	if name := path.Base(v.Row.Repo); v.Row.Repo != "" && name != "." && name != "/" {
		trail = append(trail, navLink{Href: "/tasks", Label: name})
	}
	return trail
}

// boxKeptLine is the status line's sentence about the Box of an ended task: until when it is kept, or that it was removed
// and what a message to it does then.
func boxKeptLine(t domain.Task, newer bool, now time.Time) string {
	until := t.KeptUntil(newer)
	switch {
	case !t.Ended() || until.IsZero():
		return ""
	case t.ContainersGone(now, newer):
		return "Its Box was removed " + until.UTC().Format("2 Jan 15:04") + ". A message starts it again, and " + agentOr(t.Harness, "the agent") + " reads the conversation so far first. Files it never pushed are gone."
	}
	return "Its Box is kept until " + until.UTC().Format("2 Jan 15:04") + "."
}
