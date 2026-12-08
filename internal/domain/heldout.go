package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HeldOutCase is a case a home change was not born from: a spec and the input a Run of it takes.
type HeldOutCase struct {
	Spec  string
	Input string
}

// HeldOut is the settings' held-out set: the fixture cases, and how many of each spec's newest real runs on other
// repositories join them. Recent is nil when the settings leave it out.
type HeldOut struct {
	Cases  []HeldOutCase
	Recent *int
}

// HeldOutRun is the held-out set run after the home moved from From to To, a Try per spec, or with Spec, after a
// saved task spec's new version: one Try of that version against the one before.
type HeldOutRun struct {
	ID       int64
	Spec     *HeldOutSpec
	From, To Commit
	Tries    []TryID
	// Task proposed the change To merged, as pull request Pull of the home, and is asked to revert it on a loss;
	// empty and 0 when no task or pull request did. Verdict and Change are the judged run's, as SetHeldOut keeps them.
	Task            TaskID
	Pull            int
	Verdict, Change string
	// At is when the run was kept, which is when the home moved; the merge itself is stored with no time of its own.
	At time.Time
}

// HeldOutSpec is the saved task spec in File whose version To a held-out run tries against version From.
type HeldOutSpec struct {
	File     string
	From, To int
}

// HeldOutLost is the verdict of a run whose new home lost.
const HeldOutLost = "lost"

// DefaultHeldOutRecent is how many real runs of each spec join the held-out set when the settings name no number.
// None, so a home merge runs nothing the settings did not ask for.
const DefaultHeldOutRecent = 0

// RecentRuns is how many of each spec's newest real runs join the held-out set.
func (h HeldOut) RecentRuns() int {
	if h.Recent == nil {
		return DefaultHeldOutRecent
	}
	return *h.Recent
}

func (h HeldOut) validate() error {
	if n := h.RecentRuns(); n < 0 || n > maxTryCases {
		return fmt.Errorf("%w: held_out recent is %d, not 0 to %d", ErrBadSettings, n, maxTryCases)
	}
	for _, c := range h.Cases {
		if strings.TrimSpace(c.Spec) == "" || strings.TrimSpace(c.Input) == "" {
			return fmt.Errorf("%w: a held_out case names a saved task and an input", ErrBadSettings)
		}
	}
	return nil
}

// StandingLine is the line of the newest result not withdrawn, empty when there is none.
func StandingLine(versions []ResultVersion) string {
	v, _ := StandingVersion(versions)
	return v.Line
}

func StandingVersion(versions []ResultVersion) (ResultVersion, bool) {
	for _, v := range slices.Backward(versions) {
		if v.WithdrawnAt.IsZero() {
			return v, true
		}
	}
	return ResultVersion{}, false
}

// HeldOutPlan groups the cases by spec in the order each spec first appears, each input once, at most maxTryCases a
// spec, so each spec is one Try.
func HeldOutPlan(cases []HeldOutCase) (specs []string, inputs map[string][]string) {
	inputs = map[string][]string{}
	seen := map[HeldOutCase]bool{}
	for _, c := range cases {
		if seen[c] || len(inputs[c.Spec]) >= maxTryCases {
			continue
		}
		seen[c] = true
		if _, ok := inputs[c.Spec]; !ok {
			specs = append(specs, c.Spec)
		}
		inputs[c.Spec] = append(inputs[c.Spec], c.Input)
	}
	return specs, inputs
}

// RunInput is what a Run of the task's spec takes to start it again: its pull request's page, or its repository.
func RunInput(t Task) string {
	if t.Event != nil {
		var c struct {
			PullRequest struct {
				HTMLURL string `json:"html_url"`
			} `json:"pull_request"`
		}
		if json.Unmarshal(t.Event.Context, &c) == nil && c.PullRequest.HTMLURL != "" {
			return c.PullRequest.HTMLURL
		}
	}
	return t.Repo.String()
}

var pullMark = regexp.MustCompile(`(?:^Merge pull request #|\(#)(\d+)`)

// MergedPull is the number of the pull request a home commit's message says it merged, as a merge or a squash
// writes it, or false.
func MergedPull(message string) (int, bool) {
	m := pullMark.FindStringSubmatch(message)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// HeldOutVerdict is a held-out Try judged. Ended is false while a task runs; Judged counts the cases both arms
// answered pass or fail, and Cand and Base the ones each passed of them.
type HeldOutVerdict struct {
	Ended, Lost        bool
	Judged, Cand, Base int
}

// JudgeHeldOut is lost when the new home passes fewer judged cases than the previous one. A result line that says
// neither pass nor fail is not a loss, and tokens never decide.
func JudgeHeldOut(rows []TryRow) HeldOutVerdict {
	v := HeldOutVerdict{Ended: true}
	byCase := map[string]map[TryArm]string{}
	for _, r := range rows {
		if r.Minutes < 0 {
			v.Ended = false
		}
		if byCase[r.Case] == nil {
			byCase[r.Case] = map[TryArm]string{}
		}
		byCase[r.Case][r.Arm] = r.Verdict
	}
	for _, arms := range byCase {
		cand, base := arms[ArmCand], arms[ArmBase]
		if !answered(cand) || !answered(base) {
			continue
		}
		v.Judged++
		v.Cand += passed(cand)
		v.Base += passed(base)
	}
	v.Lost = v.Ended && v.Cand < v.Base
	return v
}

// Name is the verdict as a held-out run keeps it.
func (v HeldOutVerdict) Name() string {
	switch {
	case v.Lost:
		return HeldOutLost
	case v.Judged == 0:
		return "unjudged"
	}
	return "kept"
}

func answered(verdict string) bool { return verdict == "pass" || verdict == "fail" }

func passed(verdict string) int {
	if verdict == "pass" {
		return 1
	}
	return 0
}
