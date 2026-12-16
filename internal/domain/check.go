package domain

import "strings"

// CheckConclusion is how a finished check ended. A failure blocks a merge only where the repository requires the check.
type CheckConclusion string

const (
	CheckSuccess CheckConclusion = "success"
	CheckFailure CheckConclusion = "failure"
	CheckNeutral CheckConclusion = "neutral"
	CheckSkipped CheckConclusion = "skipped"
)

// CasesCheck rolls the outcomes of a result's case rows up into its check: any fail is a failure, else any case a
// person should look at is neutral, else success. false says there is no row to roll up.
func CasesCheck(rows []CaseRow) (CheckConclusion, bool) {
	if len(rows) == 0 {
		return "", false
	}
	conclusion := CheckSuccess
	for _, r := range rows {
		switch {
		case r.Outcome == OutcomeFail:
			return CheckFailure, true
		case r.Outcome.Raised():
			conclusion = CheckNeutral
		}
	}
	return conclusion, true
}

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

func (r Revision) Short() string {
	if len(r) > 7 {
		return string(r[:7])
	}
	return string(r)
}
