package domain

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GitCacheState is how a start used its repository's mirror.
type GitCacheState string

const (
	GitCacheHit       GitCacheState = "hit"
	GitCacheFilled    GitCacheState = "first fill"
	GitCacheRefreshed GitCacheState = "refreshed"
	GitCacheNotUsed   GitCacheState = "not used"
	GitCacheBroken    GitCacheState = "broken"
	GitCacheSkipped   GitCacheState = "skipped"
)

// GitCacheFacts are what a fill measured and the mirror holds.
type GitCacheFacts struct {
	Branch           string
	Tip              Commit
	FillSeconds      float64
	FillBytes        int64
	Packs            int
	SizeBytes        int64
	FirstFillSeconds float64
}

// MirrorCheckout is what the checkout that followed the fill measured. Stderr and MirrorPath let a silent fallback to
// the forge show: a broken mirror often exits 0 and downloads everything again.
type MirrorCheckout struct {
	Seconds      float64
	FetchedBytes int64
	Failed       bool
	Stderr       string
	MirrorPath   string
}

// GitCacheUse is one start's outcome. Its fields are unexported so only the constructors make one: a reason belongs to
// not-used and broken alone, and the free amount to skipped alone.
type GitCacheUse struct {
	state     GitCacheState
	facts     GitCacheFacts
	reason    string
	free      int64
	hadMirror bool
	checked   bool
	checkout  MirrorCheckout
}

func NewGitCacheHit(f GitCacheFacts) GitCacheUse { return GitCacheUse{state: GitCacheHit, facts: f} }

// NewGitCacheFilled is the first fill, so its own time is the mirror's first-fill time.
func NewGitCacheFilled(f GitCacheFacts) GitCacheUse {
	f.FirstFillSeconds = f.FillSeconds
	return GitCacheUse{state: GitCacheFilled, facts: f}
}

func NewGitCacheRefreshed(f GitCacheFacts) GitCacheUse {
	return GitCacheUse{state: GitCacheRefreshed, facts: f}
}

func NewGitCacheNotUsed(reason string) GitCacheUse {
	return GitCacheUse{state: GitCacheNotUsed, reason: reasonOrDefault(reason)}
}

func NewGitCacheBroken(reason string) GitCacheUse {
	return GitCacheUse{state: GitCacheBroken, reason: reasonOrDefault(reason)}
}

// NewGitCacheSkipped is a fill left out for lack of disk. hadMirror says whether the start went on with a mirror as it stands.
func NewGitCacheSkipped(freeBytes int64, hadMirror bool) GitCacheUse {
	return GitCacheUse{state: GitCacheSkipped, free: max(freeBytes, 0), hadMirror: hadMirror}
}

func reasonOrDefault(r string) string {
	if r = strings.Join(strings.Fields(r), " "); r == "" {
		return "no reason was reported"
	}
	return r
}

func (u GitCacheUse) State() GitCacheState     { return u.state }
func (u GitCacheUse) Facts() GitCacheFacts     { return u.facts }
func (u GitCacheUse) Reason() string           { return u.reason }
func (u GitCacheUse) FreeBytes() int64         { return u.free }
func (u GitCacheUse) Failed() bool             { return u.state == GitCacheNotUsed || u.state == GitCacheBroken }
func (u GitCacheUse) Checkout() MirrorCheckout { return u.checkout }

// Used says the start's checkout had a mirror to read from.
func (u GitCacheUse) Used() bool {
	switch u.state {
	case GitCacheHit, GitCacheFilled, GitCacheRefreshed:
		return true
	case GitCacheSkipped:
		return u.hadMirror
	case GitCacheNotUsed, GitCacheBroken:
	}
	return false
}

// Checked records the checkout's measures and turns a used mirror into a broken one when the checkout shows the forge
// served what the mirror should have: a failure, a line naming the mirror's path, or more bytes than the bound.
func (u GitCacheUse) Checked(c MirrorCheckout, lim GitCacheLimits) GitCacheUse {
	if !u.Used() {
		return u
	}
	switch {
	case c.Failed:
		return NewGitCacheBroken("the checkout failed with the mirror in place" + lastLine(c.Stderr, ""))
	case c.MirrorPath != "" && strings.Contains(c.Stderr, c.MirrorPath):
		return NewGitCacheBroken("git complained about the mirror" + lastLine(c.Stderr, c.MirrorPath))
	case lim.CheckoutBound > 0 && c.FetchedBytes > lim.CheckoutBound:
		return NewGitCacheBroken(fmt.Sprintf("the checkout fetched %s from GitHub although the mirror was there", gcBytes(c.FetchedBytes)))
	}
	u.checked, u.checkout = true, c
	return u
}

func lastLine(stderr, mustHave string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for _, l := range slices.Backward(lines) {
		if l = strings.TrimSpace(l); l != "" && strings.Contains(l, mustHave) {
			return ": " + l
		}
	}
	return ""
}

// CheckoutLimits keeps the byte bound only for a checkout of the tip the fill recorded, which the mirror holds whole;
// any other commit fetches blobs of its own, so stderr and the exit judge it alone.
func (u GitCacheUse) CheckoutLimits(ref, commit string, lim GitCacheLimits) GitCacheLimits {
	tip := string(u.facts.Tip)
	fresh := u.state == GitCacheHit || u.state == GitCacheFilled || u.state == GitCacheRefreshed
	onTip := commit == "" || (len(commit) >= 7 && strings.HasPrefix(tip, commit))
	if !fresh || tip == "" || ref != "" || !onTip {
		lim.CheckoutBound = 0
	}
	return lim
}

// Saved is about how many seconds the start spared against a fill from nothing, from this mirror's own first fill.
// It is zero when that time is unknown or the spare is not worth a sentence.
func (u GitCacheUse) Saved() float64 {
	if u.state != GitCacheHit && u.state != GitCacheRefreshed {
		return 0
	}
	s := u.facts.FirstFillSeconds - u.facts.FillSeconds - u.checkout.Seconds
	if u.facts.FirstFillSeconds <= 0 || s < 10 {
		return 0
	}
	return s
}

// GitCacheLinePrefix heads the Run page line; the note's phase already says it, so a note's detail leaves it off.
const GitCacheLinePrefix = "Git cache: "

// GitCacheLine is the Run page line of a note's detail.
func GitCacheLine(detail string) string { return GitCacheLinePrefix + detail }

// GitCacheDetailFailed reads the failed mark off a note's detail, so the page needs no more than the text the runner sent.
func GitCacheDetailFailed(detail string) bool {
	return strings.HasPrefix(detail, string(GitCacheNotUsed)+".") || strings.HasPrefix(detail, string(GitCacheBroken)+".")
}

// Detail is the note's text after its phase: the outcome, a full stop, then plain sentences. A reason too long for
// one line is cut at a word and followed in full on a second line.
func (u GitCacheUse) Detail() string {
	what := u.outcome()
	if what == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(string(u.state) + "." + what)
	if u.checked && u.Used() {
		fmt.Fprintf(&b, " Checkout took %s and fetched %s.", gcDuration(u.checkout.Seconds), gcBytes(u.checkout.FetchedBytes))
	}
	if s := u.Saved(); s > 0 {
		fmt.Fprintf(&b, " About %s saved (the first fill here took %s).", gcDuration(roughSeconds(s)), gcDuration(u.facts.FirstFillSeconds))
	}
	if u.Failed() && cutAtWord(u.reason, maxReason) != u.reason {
		b.WriteString("\n" + u.reason)
	}
	return b.String()
}

func (u GitCacheUse) outcome() string {
	f := u.facts
	mirror := "the mirror"
	if f.Branch != "" {
		mirror += " of " + f.Branch
	}
	if f.Tip != "" {
		mirror += " at " + f.Tip.Short()
	}
	switch u.state {
	case GitCacheHit:
		return " Reused " + mirror + ", already up to date."
	case GitCacheFilled:
		return fmt.Sprintf(" Made this machine's copy of %s: fetched %s in %s. Later starts on this repository here reuse it.", mirror, gcBytes(f.FillBytes), gcDuration(f.FillSeconds))
	case GitCacheRefreshed:
		return fmt.Sprintf(" Brought %s up to date: fetched %s in %s.", mirror, gcBytes(f.FillBytes), gcDuration(f.FillSeconds))
	case GitCacheNotUsed:
		return " This start fetched from GitHub with no mirror. Why: " + cutAtWord(u.reason, maxReason)
	case GitCacheBroken:
		return " The mirror did not help this start: " + sentence(cutAtWord(u.reason, maxReason)) + " It will be removed and filled again."
	case GitCacheSkipped:
		if u.hadMirror {
			return fmt.Sprintf(" Only %s of disk was free, so the mirror was not updated. This start used it as it stands.", gcBytes(u.free))
		}
		return fmt.Sprintf(" Only %s of disk was free, so no mirror was made. This start fetched from GitHub.", gcBytes(u.free))
	}
	return ""
}

// Line is the Run page line.
func (u GitCacheUse) Line() string { return GitCacheLine(u.Detail()) }

// Note is the text of the note the runner sends.
func (u GitCacheUse) Note() string { return NoteText(PhaseGitCache, u.Detail()) }

// sentence ends s with a full stop unless it ends already, as a cut reason does with its ellipsis.
func sentence(s string) string {
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, "…") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

func roughSeconds(s float64) float64 {
	step := 300.0
	switch {
	case s < 60:
		step = 5
	case s < 3600:
		step = 60
	}
	return math.Round(s/step) * step
}

func gcBytes(n int64) string {
	v, units := float64(max(n, 0)), []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for ; i < len(units)-1 && v >= 999.5; i++ {
		v /= 1000
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d B", int64(v))
	case v >= 99.95:
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func gcDuration(sec float64) string {
	sec = max(sec, 0)
	if r := math.Round(sec*10) / 10; r < 10 {
		return fmt.Sprintf("%.1f s", r)
	}
	total := int(math.Round(sec))
	switch m, s := total/60, total%60; {
	case m == 0:
		return fmt.Sprintf("%d s", s)
	case m < 60 && s == 0:
		return fmt.Sprintf("%d min", m)
	case m < 60:
		return fmt.Sprintf("%d min %d s", m, s)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	default:
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
}

// gcDurationUnits are the units gcDuration writes, largest first.
var gcDurationUnits = []gcUnit{{"h", time.Hour}, {"min", time.Minute}, {"s", time.Second}}

type gcUnit struct {
	word string
	size time.Duration
}

// parseGCDuration reads what gcDuration wrote: number and unit pairs, each unit smaller than the one before, with a
// decimal only in a lone seconds count. It says false for anything else.
func parseGCDuration(text string) (time.Duration, bool) {
	words := strings.Fields(text)
	if len(words) == 0 || len(words)%2 != 0 || len(words) > 4 {
		return 0, false
	}
	var total time.Duration
	prev := -1
	for i := 0; i < len(words); i += 2 {
		at := slices.IndexFunc(gcDurationUnits, func(u gcUnit) bool { return u.word == words[i+1] })
		if at <= prev {
			return 0, false
		}
		prev = at
		n, ok := gcCount(words[i], len(words) == 2 && gcDurationUnits[at].word == "s")
		if !ok {
			return 0, false
		}
		total += time.Duration(math.Round(n * float64(gcDurationUnits[at].size)))
	}
	return total, true
}

// gcCount reads digits, with one point and digits after it when decimal is true.
func gcCount(s string, decimal bool) (float64, bool) {
	whole, frac, point := strings.Cut(s, ".")
	if whole == "" || !gcDigits(whole) || !gcDigits(frac) || point && (!decimal || frac == "") {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil
}

func gcDigits(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}
