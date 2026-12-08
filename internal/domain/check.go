package domain

import "strings"

// CheckConclusion is how a finished check ended. It is never a failure, so the check never blocks a merge.
type CheckConclusion string

const (
	CheckSuccess CheckConclusion = "success"
	CheckNeutral CheckConclusion = "neutral"
	CheckSkipped CheckConclusion = "skipped"
)

// Check is one task shown on the commit of its event. ExternalID is the task's id, which is how any process finds the
// check again, since nothing else keeps it. The details link is the result page, else the run page.
type Check struct {
	Name       string
	ExternalID string
	Finished   bool
	Conclusion CheckConclusion
	Title      string
	ResultURL  string
	RunURL     string
}

type CheckTarget struct {
	Repo string
	Rev  Revision
}

func CheckName(spec SpecName) string { return "moor / " + string(spec) }

func VerdictCheck(line string) (CheckConclusion, string) {
	line = strings.TrimSpace(line)
	conclusion := CheckNeutral
	if VerdictWord(line) == "pass" {
		conclusion = CheckSuccess
	}
	if first, rest, ok := strings.Cut(line, ":"); ok && !strings.ContainsAny(first, " \t") {
		if rest = strings.TrimSpace(rest); rest != "" {
			return conclusion, rest
		}
	}
	return conclusion, line
}

func (t Task) EventStarted() bool {
	return t.Spec != nil && t.Event != nil && t.StartedBy.Kind() == PersonEvent && t.DraftOf == "" && !t.Measured()
}

func (r Revision) Short() string {
	if len(r) > 7 {
		return string(r[:7])
	}
	return string(r)
}
