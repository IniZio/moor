package web

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// chipView is one output a task row shows as a pill at its end. Kind is the pill's class: pr, comment, issue or pg.
type chipView struct {
	Kind string
	Text string
}

// producedItem is one output under the title. Kind colours its pill: pr, comment or pg for a result page.
type producedItem struct {
	Text string
	URL  string
	Mono bool
	Kind string
	// Meta is the short line after the title, such as "opened 07:54".
	Meta string
}

// producedView is the Produced strip. None is the sentence shown when Items is empty, and the strip is not drawn
// when both are empty.
type producedView struct {
	Items []producedItem
	None  string
}

// numberOf reads the number of the pull request or issue a forge address names, as 12 from .../pull/12#issuecomment-9.
func numberOf(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, p := range parts[:max(len(parts)-1, 0)] {
		if p == "pull" || p == "issues" {
			return parts[i+1]
		}
	}
	return ""
}

// hashed puts a forge number after a label, as PR #12, and leaves the label alone when the address has no number.
func hashed(label, link string) string {
	if n := numberOf(link); n != "" {
		return label + " #" + n
	}
	return label
}

// chipsOf names the outputs of a listed task that a row shows, at most two: its pull requests, comments, issues and
// result page. A branch push shows on the run page only, and a comment on a number already named shows once.
func chipsOf(it domain.TaskListing) []chipView {
	var chips []chipView
	add := func(c chipView) {
		if !slices.Contains(chips, c) {
			chips = append(chips, c)
		}
	}
	for _, o := range it.Outputs {
		switch o.Kind {
		case domain.OutputPullRequest:
			label := "PR"
			if o.Draft {
				label = "Draft PR"
			}
			add(chipView{"pr", hashed(label, o.URL)})
		case domain.OutputComment:
			add(chipView{"comment", hashed("Comment", o.URL)})
		case domain.OutputIssue:
			add(chipView{"issue", hashed("Issue", o.URL)})
		case domain.OutputBranchPush:
		}
	}
	if it.Page > 0 {
		add(chipView{"pg", "Result page"})
	}
	slices.SortStableFunc(chips, func(a, b chipView) int { return slices.Index(pillOrder, a.Kind) - slices.Index(pillOrder, b.Kind) })
	return chips[:min(len(chips), 2)]
}

var pillOrder = []string{"pr", "pg", "comment", "issue"}

// branchName is the branch a push output names: its title, or the end of its address after /tree/.
func branchName(o domain.Output) string {
	if o.Title != "" {
		return o.Title
	}
	if _, name, ok := strings.Cut(o.URL, "/tree/"); ok {
		return path.Clean(name)
	}
	return ""
}

func producedText(o domain.Output) string {
	switch o.Kind {
	case domain.OutputPullRequest:
		if o.Draft {
			return hashed("Draft pull request", o.URL)
		}
		return hashed("Pull request", o.URL)
	case domain.OutputComment:
		if n := numberOf(o.URL); n != "" {
			return "Comment on #" + n
		}
		return "Comment"
	case domain.OutputIssue:
		return hashed("Issue", o.URL)
	case domain.OutputBranchPush:
		return strings.TrimSpace("branch " + branchName(o))
	}
	return ""
}

// producedOf lists what the task left outside its Box, in the order it was written, then its newest result page. A
// task with none says so, in the tense of whether it still runs.
func producedOf(t domain.Task, rows []domain.EventRow) producedView {
	var v producedView
	for _, o := range domain.OutputsOf(rows) {
		v.Items = append(v.Items, producedItem{Text: producedText(o), URL: o.URL, Kind: producedKind(o), Meta: producedMeta(o)})
	}
	if page := domain.NewestPublished(rows).Version; page > 0 {
		v.Items = append(v.Items, producedItem{Text: fmt.Sprintf("result page v%d", page), URL: fmt.Sprintf("#result-v%d", page), Kind: "pg"})
	}
	switch {
	case len(v.Items) > 0:
	case t.State.Live():
	default:
		v.None = "Nothing left the Box."
	}
	return v
}

// producedMeta is when the task made an output, in a word of what it made.
func producedMeta(o domain.Output) string {
	verb := "opened"
	switch o.Kind {
	case domain.OutputComment:
		verb = "posted"
	case domain.OutputBranchPush:
		verb = "pushed"
	case domain.OutputPullRequest, domain.OutputIssue:
	}
	if o.At.IsZero() {
		return ""
	}
	return verb + " " + hhmm(o.At)
}

func producedKind(o domain.Output) string {
	switch o.Kind {
	case domain.OutputPullRequest:
		return "pr"
	case domain.OutputComment:
		return "comment"
	case domain.OutputBranchPush:
		return "branch"
	case domain.OutputIssue:
	}
	return ""
}

// slackOf is the task's post to its repository's Slack channel when it failed, with the reason. A post that went
// through shows nothing.
func slackOf(tl *timeline) *answerView {
	n, ok := tl.notes[domain.PhaseSlackFailed]
	if !ok {
		return nil
	}
	return &answerView{Text: "Message to Slack", At: "not posted: " + n.detail}
}
