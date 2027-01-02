package web

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The keys of the parts, which are also the last path segment of a part's page.
const (
	partSetup  = "setup"
	partAgent  = "agent"
	partReview = "review"
	partAnswer = "answer"
)

var partKeys = []string{partSetup, partAgent, partReview, partAnswer}

var partNames = map[string]string{partSetup: "Set up", partAgent: "Agent", partReview: "Self-check", partAnswer: "Reply"}

type span struct{ from, to time.Time }

// published is a published row read as a result version.
type published struct {
	seq int64
	at  time.Time
	domain.PublishedData
}

type delivered struct {
	at time.Time
	domain.DeliveredData
	// url is the posted comment on its forge, and is empty when the source gives none.
	url string
}

type note struct {
	at     time.Time
	text   string
	detail string
}

// checkout is one work tree's checkout as its latest note told it: the ref and commit and the submodules it
// left out, or git's reason it failed.
type checkout struct {
	at          time.Time
	ref, commit string
	leftOut     string
	failed      string
}

func checkoutOf(phase, what string, at time.Time) checkout {
	if phase == domain.PhaseCheckoutFailed {
		return checkout{at: at, failed: what}
	}
	what, leftOut := domain.SplitLeftOut(what)
	ref, commit, _ := strings.Cut(what, " at ")
	return checkout{at: at, ref: ref, commit: commit, leftOut: leftOut}
}

// lines are the ref and the commit as two lines and the submodules left out as a third, or the reason the checkout failed.
func (c checkout) lines() []string {
	switch {
	case c.at.IsZero():
		return nil
	case c.failed != "":
		return []string{c.failed}
	case c.commit == "":
		return []string{c.ref}
	}
	out := []string{c.ref, "at " + c.commit}
	if c.leftOut != "" {
		out = append(out, c.leftOutLine())
	}
	return out
}

// leftOutLine says which submodules the checkout left out, and why.
func (c checkout) leftOutLine() string {
	return "left out " + c.leftOut + domain.LeftOutTail
}

// pull is one image pulled for the task. A runner that tells the start of a pull gives began, and the end gives ended
// and took. A pull with no ended is under way, and an older runner's, which told only the end, has no began.
type pull struct {
	image string
	began time.Time
	ended time.Time
	took  string
}

// timeline is what the event rows of a task say about its parts: when each part ran, how it ended, and the
// facts that fill its steps. The rows are the only source, so a replica that reads them draws the same page.
type timeline struct {
	names    personNames
	spans    map[string][]span
	queued   time.Time
	picked   time.Time
	up       time.Time
	endState domain.State
	endedIn  string
	// endReason is the reason of the row that ended the task last.
	endReason string
	notes     map[string]note
	// copies are the notes that a copy of a repository is ready, in the order they came. A phase of one note would keep
	// only the last, and a repository's copy can open twice.
	copies []domain.CopyNote
	// layout is where the task's work trees live, and checkouts each tree's checkout by its directory below it.
	layout    domain.Layout
	checkouts map[string]checkout
	// pulls are the images pulled for the task, in order. A phase of one note would keep only the last.
	pulls []pull
	// box holds the notes and pulls of the Boxes' starts, which follow the first Box row: a Box started with the task
	// wrote none, and its notes stay under Set up.
	box boxTimelines
	// published are the versions of the main output, which the parts of the task follow, and others those of each other
	// output, in the order each was first published.
	published []published
	others    [][]published
	delivered []delivered
	// unposted are the reasons the answer was not posted, one for each time the tries were over.
	unposted []string
	// reviewSeq is the seq of the row that sent the review prompt, zero while it is not sent.
	reviewSeq int64
	current   string
	since     time.Time
	// ended is when the task's run ended, zero while it runs, and idle the time it sat ended before a reopen queued it
	// again, which its worked time leaves out.
	ended time.Time
	idle  time.Duration
}

func newTimeline() *timeline {
	return &timeline{spans: map[string][]span{}, notes: map[string]note{}, checkouts: map[string]checkout{}}
}

// readTimeline folds the rows of a task, in seq order, into its timeline. A task with a review prompt hands its
// agent over to review at the first publish.
func readTimeline(t domain.Task, rows []domain.EventRow) *timeline {
	tl := newTimeline()
	tl.layout = t.Layout()
	for _, r := range rows {
		switch r.Kind {
		case domain.KindState:
			tl.state(r)
		case domain.KindNote:
			tl.note(r)
		case domain.KindPublished:
			tl.publish(t, r)
		case domain.KindDelivered:
			var d domain.DeliveredData
			if json.Unmarshal(r.Data, &d) == nil {
				tl.delivered = append(tl.delivered, delivered{at: r.At, DeliveredData: d})
			}
		case domain.KindBox:
			tl.box.row(r)
		case domain.KindScreenTaken, domain.KindScreenReturned:
			tl.box.hand(r)
		case domain.KindError:
			var d domain.ErrorData
			if tl.current == partAnswer && json.Unmarshal(r.Data, &d) == nil {
				tl.unposted = append(tl.unposted, clock(r.At)+" "+d.Text)
			}
		case domain.KindHome, domain.KindPolicy, domain.KindOutput, domain.KindAsk,
			domain.KindMessage, domain.KindTool, domain.KindPlan:
		}
	}
	return tl
}

func (tl *timeline) open(part string, at time.Time) {
	tl.close(at)
	tl.current, tl.since = part, at
}

func (tl *timeline) close(at time.Time) {
	if tl.current == "" {
		return
	}
	tl.spans[tl.current] = append(tl.spans[tl.current], span{from: tl.since, to: at})
	tl.current = ""
}

func (tl *timeline) state(r domain.EventRow) {
	var d domain.StateData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	to, err := domain.ParseState(d.To)
	if err != nil {
		return
	}
	switch to {
	case domain.Queued:
		tl.reopened(r.At)
		tl.queued = r.At
		tl.open(partSetup, r.At)
	case domain.Starting:
		tl.picked = r.At
		if tl.current != partSetup {
			tl.open(partSetup, r.At)
		}
	case domain.Running:
		if tl.up.IsZero() {
			tl.up = r.At
		}
		tl.open(partAgent, r.At)
	case domain.Waiting:
	case domain.Delivering:
		tl.open(partAnswer, r.At)
	case domain.Done, domain.Failed, domain.Unanswered, domain.Cancelled, domain.Superseded:
		tl.endState, tl.endedIn, tl.endReason = to, tl.current, d.Reason
		tl.ended = r.At
		tl.close(r.At)
	}
}

// reopened starts a new run of a task queued again after it ended: Activity shows the parts and steps of the newest run
// alone, so the spans, notes and checkouts of the run before are dropped, and the time between the runs is counted as idle.
func (tl *timeline) reopened(at time.Time) {
	if tl.ended.IsZero() {
		return
	}
	tl.idle += max(at.Sub(tl.ended), 0)
	tl.ended, tl.up, tl.picked = time.Time{}, time.Time{}, time.Time{}
	tl.endState, tl.endedIn, tl.endReason = 0, "", ""
	tl.spans, tl.notes, tl.checkouts, tl.pulls, tl.copies = map[string][]span{}, map[string]note{}, map[string]checkout{}, nil, nil
}

func (tl *timeline) note(r domain.EventRow) {
	var d domain.NoteData
	if json.Unmarshal(r.Data, &d) != nil {
		return
	}
	if c, ok := domain.ReadCopyNote(d.Text); ok {
		tl.copies = append(tl.copies, c)
		return
	}
	tl.phaseNote(r, d.Text)
}

// phaseNote keeps the note under its phase, the last of each, and tracks the pulls and the review it tells of.
func (tl *timeline) phaseNote(r domain.EventRow, text string) {
	phase, detail := domain.NotePhase(text)
	n := note{at: r.At, text: text, detail: detail}
	inBox := tl.box.latest != nil && boxPhases[phase]
	if (phase == domain.PhaseCheckout || phase == domain.PhaseCheckoutFailed) && (!inBox || tl.layout == domain.LayoutPerRepo) {
		dir, what := tl.layout.CheckoutOf(detail)
		tl.checkouts[dir] = checkoutOf(phase, what, r.At)
		return
	}
	notes, pulls := tl.notes, &tl.pulls
	if inBox {
		notes, pulls = tl.box.latest.notes, &tl.box.latest.pulls
	}
	notes[phase] = n
	switch phase {
	case domain.PhasePulling:
		*pulls = append(*pulls, pull{image: detail, began: r.At})
	case domain.PhasePulled:
		*pulls = pulled(*pulls, n)
	}
	if phase == domain.PhaseReview && tl.reviewSeq == 0 {
		tl.reviewSeq = r.Seq
	}
}

// pulled closes the pull the note ends, the latest of its image that is still under way, or adds one that no note began.
func pulled(pulls []pull, n note) []pull {
	image, took, _ := strings.Cut(n.detail, " in ")
	for i := len(pulls) - 1; i >= 0; i-- {
		if p := &pulls[i]; p.image == image && p.ended.IsZero() {
			p.ended, p.took = n.at, took
			return pulls
		}
	}
	return append(pulls, pull{image: image, ended: n.at, took: took})
}

func (tl *timeline) publish(t domain.Task, r domain.EventRow) {
	p := published{seq: r.Seq, at: r.At}
	if json.Unmarshal(r.Data, &p.PublishedData) != nil {
		return
	}
	if len(tl.published) > 0 && p.OutputName() != tl.published[0].OutputName() {
		tl.publishOther(p)
		return
	}
	tl.published = append(tl.published, p)
	switch {
	case t.ReviewPrompt != "" && len(tl.published) == 1 && tl.current == partAgent:
		tl.open(partReview, r.At)
	case tl.current == partReview:
		tl.close(r.At)
	}
}

func (tl *timeline) publishOther(p published) {
	for i, o := range tl.others {
		if o[0].OutputName() == p.OutputName() {
			tl.others[i] = append(o, p)
			return
		}
	}
	tl.others = append(tl.others, []published{p})
}

// versionName is the main output's version made by the nth publish of the task, such as "v2".
func (tl *timeline) versionName(n int) string {
	for _, p := range tl.published {
		if p.Version == n {
			return p.Name()
		}
	}
	return "v" + strconv.Itoa(n)
}

// reached tells whether the task has gone into the part, so that the left list shows it.
func (tl *timeline) reached(part string) bool { return len(tl.spans[part]) > 0 || tl.current == part }

// began is when the task first went into the part, the zero time when it has not.
func (tl *timeline) began(part string) time.Time {
	if s := tl.spans[part]; len(s) > 0 {
		return s[0].from
	}
	if tl.current == part {
		return tl.since
	}
	return time.Time{}
}

// total is how long the task has been in the part, counting a stay still open up to now.
func (tl *timeline) total(part string, now time.Time) time.Duration {
	var sum time.Duration
	for _, s := range tl.spans[part] {
		sum += max(s.to.Sub(s.from), 0)
	}
	if tl.current == part {
		sum += max(now.Sub(tl.since), 0)
	}
	return sum
}

// until is when the task last left the part, or now while it is in it, so an open step of a part left ends there.
func (tl *timeline) until(part string, now time.Time) time.Time {
	if n := len(tl.spans[part]); tl.current != part && n > 0 {
		return tl.spans[part][n-1].to
	}
	return now
}

// answerStart is when the stay in Answer that posted at at began.
func (tl *timeline) answerStart(at time.Time) time.Time {
	begin := at
	for _, s := range tl.spans[partAnswer] {
		if !s.from.After(at) {
			begin = s.from
		}
	}
	return begin
}

// lastStay is how long the latest stay in the part lasted, up to now when it is still open.
func (tl *timeline) lastStay(part string, now time.Time) time.Duration {
	if tl.current == part {
		return max(now.Sub(tl.since), 0)
	}
	if n := len(tl.spans[part]); n > 0 {
		return max(tl.spans[part][n-1].to.Sub(tl.spans[part][n-1].from), 0)
	}
	return 0
}

// markOf is the icon a part shows: running while the task is in it, failed or cancelled when the task ended there,
// and done once the task has moved past it.
func (tl *timeline) markOf(part string) domain.StateGroup {
	switch {
	case tl.current == part:
		return domain.GroupRunning
	case tl.endedIn != part:
		return domain.GroupDone
	case tl.endState.Group() == domain.GroupFailed:
		return domain.GroupFailed
	case tl.endState == domain.Cancelled || tl.endState == domain.Superseded:
		return domain.GroupCancelled
	}
	return domain.GroupDone
}

// stopCause is why a task ended stopped, which the thread's end line and the last Activity line say.
type stopCause string

const (
	// stopPerson is a person who pressed Stop, and any other cancel that names no cause of its own.
	stopPerson stopCause = "person"
	// stopReplaced is a newer task of the same saved task on the same pull request or repository, which replaced it.
	stopReplaced stopCause = "replaced"
	// stopRevoked is a person revoking the machine a Prepare task was queued for, before it started.
	stopRevoked stopCause = "revoked"
	stopImage   stopCause = "image"
)

// stopped is why the task ended stopped, and empty for a task that did not.
func (tl *timeline) stopped() stopCause {
	switch {
	case tl.endState == domain.Superseded:
		return stopReplaced
	case tl.endState == domain.Cancelled && (tl.endReason == domain.ReasonMachineRevoked || tl.endReason == domain.ReasonMachineRevokedBefore):
		return stopRevoked
	case tl.endState == domain.Cancelled && tl.endReason == domain.ReasonBoxImageChanged:
		return stopImage
	case tl.endState == domain.Cancelled:
		return stopPerson
	}
	return ""
}

// reviewBefore tells whether the version was published before the review prompt went out.
func (tl *timeline) reviewBefore(t domain.Task, p published) bool {
	if tl.reviewSeq != 0 {
		return p.seq < tl.reviewSeq
	}
	return t.ReviewPrompt != "" && len(tl.published) > 0 && p.seq == tl.published[0].seq
}

func clock(t time.Time) string { return t.UTC().Format("15:04:05") }

func hhmm(t time.Time) string { return t.UTC().Format("15:04") }

// clockAt is the clock time of t, empty for the zero time that a row not yet written leaves.
func clockAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return hhmm(t)
}

func lines(text string) []string { return strings.Split(strings.TrimRight(text, "\n"), "\n") }
