package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
)

// OutputKind is what a task left on its forge.
type OutputKind string

const (
	OutputPullRequest OutputKind = "pull_request"
	OutputComment     OutputKind = "comment"
	OutputBranchPush  OutputKind = "branch_push"
	OutputIssue       OutputKind = "issue"
)

// OutputData is the data of an output row. URL is a page a person opens on the forge, and names the output: a
// later row with the same URL changes the same output, as a draft pull request marked ready does.
type OutputData struct {
	Kind  OutputKind `json:"kind"`
	URL   string     `json:"url"`
	Title string     `json:"title,omitempty"`
	Draft bool       `json:"draft,omitempty"`
}

// Output is what the task produced at one URL, as its newest row says, and when its first row was written.
type Output struct {
	OutputData
	At time.Time
}

const maxOutputTitle = 200

var errBadOutput = errors.New("an output is a known kind and an http or https address with no space")

// ParseOutput checks an output a proxy reported and keeps its title to one short line.
func ParseOutput(d OutputData) (OutputData, error) {
	switch d.Kind {
	case OutputPullRequest, OutputComment, OutputBranchPush, OutputIssue:
	default:
		return OutputData{}, errBadOutput
	}
	web := strings.HasPrefix(d.URL, "https://") || strings.HasPrefix(d.URL, "http://")
	if !web || len(d.URL) > 2048 || strings.ContainsFunc(d.URL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return OutputData{}, errBadOutput
	}
	title := []rune(strings.Join(strings.Fields(d.Title), " "))
	if len(title) > maxOutputTitle {
		title = append(title[:maxOutputTitle-1], '…')
	}
	d.Title = string(title)
	return d, nil
}

// OutputsOf reads a task's outputs from its rows in seq order: each output row, and each delivered answer that has a
// link. Rows with the same URL make one output in the place of the first, with the newest row's kind, draft flag and
// title, an empty title keeping the one before.
func OutputsOf(rows []EventRow) []Output {
	var out []Output
	at := map[string]int{}
	for _, r := range rows {
		d, ok := outputOf(r)
		if !ok {
			continue
		}
		i, seen := at[d.URL]
		if !seen {
			at[d.URL] = len(out)
			out = append(out, Output{OutputData: d, At: r.At})
			continue
		}
		if d.Title == "" {
			d.Title = out[i].Title
		}
		out[i].OutputData = d
	}
	return out
}

func outputOf(r EventRow) (OutputData, bool) {
	if r.Kind == KindDelivered {
		var d DeliveredData
		ok := json.Unmarshal(r.Data, &d) == nil && d.URL != ""
		return OutputData{Kind: OutputComment, URL: d.URL, Title: "Reply on " + d.Target}, ok
	}
	var d OutputData
	return d, r.Kind == KindOutput && json.Unmarshal(r.Data, &d) == nil && d.URL != ""
}
