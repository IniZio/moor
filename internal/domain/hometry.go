package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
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

// BadTryError is a Try that cannot start, and why. Arg names the field of the start that is at fault, as a caller
// writes it, and is empty when no one field is.
type BadTryError struct{ Why, Arg string }

func (e *BadTryError) Error() string { return e.Why }

// TryStart is a Try to start: the spec run on each case N times per arm, the arms differing by Change alone.
type TryStart struct {
	Spec   string
	Cases  []string
	Change TryChange
	N      int
	// Key is the caller's own name for this start, empty for none: the same person's start sent again with the same
	// key is the Try it made, not a second one.
	Key string
	// Inputs are the saved task's inputs given by name, the same for both arms. An arm resolves them as a Run does, with
	// its own spec's defaults.
	Inputs map[string]string
}

// TryChange is what a Try's two arms differ in: the home, the saved task, or both at once. A reader asks which with
// HomeChange and SavedChange, not by the type that answers.
type TryChange interface {
	problem() (arg, why string)
	// HomeChange is the home refs the arms run at, false when both arms run at the newest home.
	HomeChange() (HomeRefs, bool)
	// SavedChange is the saved task the arms differ in, false when both run the live saved task.
	SavedChange() (SpecVersions, bool)
}

// HomeRefs runs the candidate with the home at Ref and the baseline at BaseRef, empty for the newest home.
type HomeRefs struct{ Ref, BaseRef string }

func (h HomeRefs) problem() (string, string) {
	if strings.TrimSpace(h.Ref) == "" {
		return "home_ref", "name the home ref to try"
	}
	return "", ""
}

func (h HomeRefs) HomeChange() (HomeRefs, bool) { return h, true }

func (h HomeRefs) SavedChange() (SpecVersions, bool) { return SpecVersions{}, false }

// At is the home ref the arm runs at.
func (h HomeRefs) At(arm TryArm) string {
	if arm == ArmCand {
		return h.Ref
	}
	return h.BaseRef
}

// SpecVersions runs the candidate on Text, an unsaved draft, or else on the saved Version, and the baseline on the
// saved Base, 0 for the version live when the Try starts. AtHome, when it names a ref, also runs the candidate with
// the home at that ref and the baseline at its base ref, so that one Try measures a saved task and the home it needs.
type SpecVersions struct {
	Text    string
	Version int
	Base    int
	AtHome  HomeRefs `json:",omitzero"`
}

func (s SpecVersions) HomeChange() (HomeRefs, bool) { return s.AtHome, s.AtHome != HomeRefs{} }

func (s SpecVersions) SavedChange() (SpecVersions, bool) { return s, true }

func (s SpecVersions) problem() (string, string) {
	switch {
	case s.Version < 0:
		return "spec_version", "saved task versions count from 1"
	case s.Base < 0:
		return "base_version", "saved task versions count from 1"
	case (s.Text == "") == (s.Version == 0):
		return "spec_text", "give the candidate saved task as text or as a saved version, one of the two"
	case s.Version != 0 && s.Version == s.Base:
		return "spec_version", "the candidate and the baseline are the same version"
	case s.AtHome != HomeRefs{}:
		return s.AtHome.problem()
	}
	return "", ""
}

// Over is the Try with its baseline named: the live version when it names none. It refuses a candidate that is then
// the baseline.
func (s SpecVersions) Over(live int) (SpecVersions, error) {
	if s.Base == 0 {
		s.Base = live
	}
	if arg, why := s.problem(); why != "" {
		return s, &BadTryError{Why: why, Arg: arg}
	}
	return s, nil
}

// TryFields are the fields a caller names a Try's change with, read at the boundary into one TryChange.
type TryFields struct {
	HomeRef, BaseRef, SpecText string
	SpecVersion, BaseVersion   int
}

// Change is what the fields name: the home refs, the saved task, or the saved task with the home refs when they name
// both. Fields that name neither give home refs of none, which Check refuses.
func (f TryFields) Change() TryChange {
	home := HomeRefs{Ref: f.HomeRef, BaseRef: f.BaseRef}
	if f.SpecText == "" && f.SpecVersion == 0 && f.BaseVersion == 0 {
		return home
	}
	return SpecVersions{Text: f.SpecText, Version: f.SpecVersion, Base: f.BaseVersion, AtHome: home}
}

func (s TryStart) Check() error {
	arg, why := "", ""
	if s.Change != nil {
		arg, why = s.Change.problem()
	}
	switch {
	case strings.TrimSpace(s.Spec) == "":
		arg, why = "spec", "name the saved task"
	case s.Change == nil:
		arg, why = "home_ref", "name the home ref or the saved task version to try"
	case why != "":
	case len(s.Cases) == 0 || len(s.Cases) > maxTryCases:
		arg, why = "cases", fmt.Sprintf("give 1 to %d cases", maxTryCases)
	case s.N < 1 || s.N > maxTryRuns:
		arg, why = "runs", fmt.Sprintf("run each case 1 to %d times per arm", maxTryRuns)
	default:
		return nil
	}
	return &BadTryError{Why: why, Arg: arg}
}

// Digest names the start as its caller sent it: its spec, cases, runs, change and inputs. A start sent again with a
// key asks for the Try the key made only when the two digests are the same.
func (s TryStart) Digest() string {
	inputs := s.Inputs
	if len(inputs) == 0 {
		inputs = nil
	}
	// Strings, ints and a map of strings always encode.
	b, _ := json.Marshal(struct {
		Spec   string
		Cases  []string
		N      int
		Change TryChange
		Inputs map[string]string
	}{s.Spec, s.Cases, s.N, s.Change, inputs})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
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

// HomeTry is a started Try and the tasks it started, in start order.
type HomeTry struct {
	TryStart
	// Sent is the Digest of the start as its caller sent it, before the Try named its baseline; empty for a Try kept
	// before Tries kept one.
	Sent    string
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

// ArmStartError is why a Try started no more of its tasks: the task of Arm on Case did not start, with Err.
type ArmStartError struct {
	Arm  TryArm
	Case string
	Err  error
}

func (e *ArmStartError) Error() string {
	return fmt.Sprintf("start %s of %s: %v", e.Arm, e.Case, e.Err)
}
func (e *ArmStartError) Unwrap() error { return e.Err }

// TryRow is one task's line of the compare table. Usage is nil when its harness's transcript was not read, and
// Minutes is negative while the task runs.
type TryRow struct {
	TryTask
	// Lock is the task's start record, nil until it has one.
	Lock    *Lock
	Verdict string
	// Results are the rows of the case tables in the summary of the task's newest standing result, none when it has no
	// summary.
	Results  []CaseRow
	Usage    *Usage
	Minutes  float64
	Asks     int
	Refusals int
	// Tasks is how many tasks the arm ran, the first task and each task started inside it. Usage, Minutes, Asks and
	// Refusals sum over them; Verdict, Results and Lock are the first task's.
	Tasks int
	// Made is what the arm made on its copies and in its tasks' proposals, over all its repositories, nil when its first
	// task is not measured: a Try from before copies kept none of it, which is not the same as having made nothing.
	Made *ArmMade
}

// Measured tells whether the row knows what its arm made: a Try measured its first task on copies.
func (r TryRow) Measured() bool { return r.Made != nil }

// Verdict is the first word of the result line when it says pass or fail, and else the task's state.
func Verdict(s State, line string) string {
	if word := VerdictWord(line); word == "pass" || word == "fail" {
		return word
	}
	return s.String()
}

func VerdictWord(line string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return strings.ToLower(strings.TrimRight(word, ".:,;!"))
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

// StartDiff is a part of the start records that the two arms of a Try did not share: what it is, and its value in the
// first pair of a candidate's task and a baseline's that differed.
type StartDiff struct{ What, Cand, Base string }

// StartDiffs names what the arms' start records differ in: the settings version and each image. It pairs the n-th
// task of an arm with the n-th of the other on the same case, and leaves a part out of a pair when either record does
// not know it. Arms that started alike give none.
func StartDiffs(rows []TryRow) []StartDiff {
	type caseArm struct {
		name string
		arm  TryArm
	}
	var cases []string
	locks := map[caseArm][]*Lock{}
	for _, r := range rows {
		if !slices.Contains(cases, r.Case) {
			cases = append(cases, r.Case)
		}
		locks[caseArm{r.Case, r.Arm}] = append(locks[caseArm{r.Case, r.Arm}], r.Lock)
	}
	var out []StartDiff
	for _, c := range cases {
		cand, base := locks[caseArm{c, ArmCand}], locks[caseArm{c, ArmBase}]
		for i := range min(len(cand), len(base)) {
			out = addStartParts(out, cand[i], base[i])
		}
	}
	return out
}

// addStartParts adds to out each part in which the records differ that out does not name yet.
func addStartParts(out []StartDiff, cand, base *Lock) []StartDiff {
	if cand == nil || base == nil {
		return out
	}
	for _, d := range startParts(*cand, *base) {
		if !slices.ContainsFunc(out, func(o StartDiff) bool { return o.What == d.What }) {
			out = append(out, d)
		}
	}
	return out
}

// startParts is the settings version and images in which two start records differ, in the order they are listed.
func startParts(cand, base Lock) []StartDiff {
	version := func(l Lock) string {
		v, _, _ := strings.Cut(l.Settings, " ")
		return v
	}
	var out []StartDiff
	for _, p := range []StartDiff{
		{"settings", version(cand), version(base)},
		{"box image", cand.Images.Box, base.Images.Box},
		{"desk image", cand.Images.Desk, base.Images.Desk},
		{"relay image", cand.Images.Relay, base.Images.Relay},
		{"proxy image", cand.Images.Proxy, base.Images.Proxy},
	} {
		if p.Cand != "" && p.Base != "" && p.Cand != p.Base {
			out = append(out, p)
		}
	}
	return out
}
