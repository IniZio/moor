package domain

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// TryArm is the side of a Try a task ran on: the candidate home ref or the baseline.
type TryArm string

const (
	ArmCand TryArm = "cand"
	ArmBase TryArm = "base"
)

// TryArms are the arms in the order each case starts them.
var TryArms = []TryArm{ArmCand, ArmBase}

type TryID int64

const (
	maxTryCases = 20
	maxTryRuns  = 5
)

// BadTryError is a Try that cannot start, and why.
type BadTryError struct{ Why string }

func (e *BadTryError) Error() string { return e.Why }

// TryStart is a Try to start: the spec run on each case N times per arm, with the home at HomeRef and at BaseRef,
// which is empty for the newest home.
type TryStart struct {
	Spec    string
	Cases   []string
	HomeRef string
	BaseRef string
	N       int
}

func (s TryStart) Check() error {
	why := ""
	switch {
	case strings.TrimSpace(s.Spec) == "":
		why = "name the task spec"
	case strings.TrimSpace(s.HomeRef) == "":
		why = "name the home ref to try"
	case len(s.Cases) == 0 || len(s.Cases) > maxTryCases:
		why = fmt.Sprintf("give 1 to %d cases", maxTryCases)
	case s.N < 1 || s.N > maxTryRuns:
		why = fmt.Sprintf("run each case 1 to %d times per arm", maxTryRuns)
	default:
		return nil
	}
	return &BadTryError{Why: why}
}

// Plan is the tasks to start, in order: each run of each case, the candidate then the baseline, so both arms meet
// the same machines and repository tips.
func (s TryStart) Plan() []TryTask {
	var out []TryTask
	for range s.N {
		for _, c := range s.Cases {
			for _, arm := range TryArms {
				out = append(out, TryTask{Arm: arm, Case: c})
			}
		}
	}
	return out
}

// Ref is the home ref the arm runs at.
func (s TryStart) Ref(arm TryArm) string {
	if arm == ArmCand {
		return s.HomeRef
	}
	return s.BaseRef
}

// HomeTry is a started Try and the tasks it started, in start order.
type HomeTry struct {
	TryStart
	ID      TryID
	By      Person
	Created time.Time
	Tasks   []TryTask
}

type TryTask struct {
	Task TaskID
	Arm  TryArm
	Case string
}

// TryRow is one task's line of the compare table. Usage is nil when its harness's transcript was not read, and
// Minutes is negative while the task runs.
type TryRow struct {
	TryTask
	Verdict  string
	Usage    *Usage
	Minutes  float64
	Asks     int
	Refusals int
}

// Verdict is the first word of the result line when it says pass or fail, and else the task's state.
func Verdict(s State, line string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	word = strings.ToLower(strings.TrimRight(word, ".:,;!"))
	if word == "pass" || word == "fail" {
		return word
	}
	return s.String()
}

// TryDelta sums the table up: the candidate's passes less the baseline's, out of the runs of one arm, and the
// candidate's mean tokens and minutes against the baseline's, from the rows that have them.
func TryDelta(rows []TryRow) string {
	var pass, runs [2]int
	var tokens, minutes [2][]float64
	for _, r := range rows {
		i := 0
		if r.Arm == ArmBase {
			i = 1
		}
		runs[i]++
		if r.Verdict == "pass" {
			pass[i]++
		}
		if r.Usage != nil {
			tokens[i] = append(tokens[i], float64(r.Usage.Tokens))
		}
		if r.Minutes >= 0 {
			minutes[i] = append(minutes[i], r.Minutes)
		}
	}
	parts := []string{fmt.Sprintf("pass %+d/%d", pass[0]-pass[1], runs[0])}
	parts = append(parts, change("tokens", tokens)...)
	parts = append(parts, change("minutes", minutes)...)
	return strings.Join(parts, ", ")
}

// ArmSum is one arm's line of an experiment: its runs, the ones that passed, and the mean tokens and minutes of the
// runs that have them, negative when none does.
type ArmSum struct {
	Arm        string  `json:"arm"`
	Runs       int     `json:"runs"`
	Pass       int     `json:"pass"`
	MeanTokens float64 `json:"mean_tokens"`
	MeanMin    float64 `json:"mean_minutes"`
}

// ArmSums sums the rows per arm, in the order each arm first appears.
func ArmSums(rows []TryRow) []ArmSum {
	var arms []TryArm
	tokens, minutes := map[TryArm][]float64{}, map[TryArm][]float64{}
	sums := map[TryArm]*ArmSum{}
	for _, r := range rows {
		s, ok := sums[r.Arm]
		if !ok {
			s = &ArmSum{Arm: string(r.Arm)}
			sums[r.Arm], arms = s, append(arms, r.Arm)
		}
		s.Runs++
		if r.Verdict == "pass" {
			s.Pass++
		}
		if r.Usage != nil {
			tokens[r.Arm] = append(tokens[r.Arm], float64(r.Usage.Tokens))
		}
		if r.Minutes >= 0 {
			minutes[r.Arm] = append(minutes[r.Arm], r.Minutes)
		}
	}
	out := make([]ArmSum, len(arms))
	for i, a := range arms {
		out[i] = *sums[a]
		out[i].MeanTokens, out[i].MeanMin = mean(tokens[a]), mean(minutes[a])
	}
	return out
}

func change(name string, v [2][]float64) []string {
	a, b := mean(v[0]), mean(v[1])
	if a < 0 || b <= 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s %+d%%", name, int(math.Round((a-b)/b*100)))}
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return -1
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}
