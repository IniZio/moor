package web

import (
	"regexp"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

type failView struct {
	Part   string
	Key    string
	Line   string
	Next   string
	Reason string
}

// failClass is one kind of failure told in a plain line and a next step. A failed task cannot take a message, so no
// next step asks for one.
type failClass struct {
	words      []string
	pattern    *regexp.Regexp
	line, next string
}

// failClasses are tried in order, so the first match names the cause: a refused credential on a checkout is a
// credential problem, not a checkout one.
var failClasses = []failClass{
	{
		words: []string{"the comment could not be posted"},
		line:  "The comment could not be posted.", next: "The result is kept. Press Post again to put it on the pull request, or re-run it.",
	},
	{
		words: []string{"time limit"},
		line:  "The task ran out of time.", next: "Re-run it with a smaller task, or split the work in two.",
	},
	{
		words: []string{"machine revoked", "gone from its machine", "no machine"},
		line:  "The machine running this task went away.", next: "Re-run it. A new run starts on a machine that is online.",
	},
	{
		words: []string{"out of memory", "oomkilled"}, pattern: regexp.MustCompile(`code 137\b`),
		line: "The Box ran out of memory.", next: "Re-run it with a smaller task, such as one page at a time.",
	},
	{
		words: []string{"bad credentials", "authentication failed", "permission denied", "unauthorized", "credential"}, pattern: regexp.MustCompile(`\b40[13]\b`),
		line: "A connection was refused.", next: "Check the connection in Settings, then re-run it.",
	},
	{
		words: []string{"check out "},
		line:  "The Box could not check out the repository.", next: "Check that the repository still exists and the app can read it, then re-run it.",
	},
	{
		words: []string{"setup failed", "setup command"},
		line:  "The Box did not finish its setup.", next: "Fix the setup command, then re-run it. Repositories lists the command for each repository.",
	},
}

func (c failClass) matches(reason string) bool {
	low := strings.ToLower(reason)
	for _, w := range c.words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return c.pattern != nil && c.pattern.MatchString(low)
}

func failOf(t domain.Task, tl *timeline) *failView {
	if t.State.Group() != domain.GroupFailed {
		return nil
	}
	key := tl.endedIn
	if key == "" {
		key = partAgent
	}
	v := &failView{
		Part: partNames[key], Key: key, Reason: t.Failure,
		Line: partNames[key] + " failed.", Next: "Re-run it. The reason is folded below.",
	}
	for _, c := range failClasses {
		if c.matches(t.Failure) {
			v.Line, v.Next = c.line, c.next
			break
		}
	}
	if t.DraftOf != "" {
		v.Next = draftNext.Replace(v.Next)
	}
	return v
}

var draftNext = strings.NewReplacer("Re-run it", "Try it again from the editor", "re-run it", "try it again from the editor")
