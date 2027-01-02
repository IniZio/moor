package web

import (
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// markPending is the icon of a step the task has not reached.
const markPending domain.StateGroup = "pending"

const (
	setupStepName    = "Run the setup line"
	resumedStepName  = "Carry on after a runner restart"
	gitCacheStepName = "Use the git cache"
)

type stepView struct {
	Name string
	Mark domain.StateGroup
	Dur  string
	// At is the clock time the step began, empty when no row tells it.
	At  string
	Log []string
	// URL is where the step's work went on its forge, such as the comment an answer posted, and is empty without one.
	URL string
	// Task is a task the name ends with, linked, such as the one that replaced this task, and is empty without one.
	Task string
}

type partView struct {
	Key  string
	Name string
	Mark domain.StateGroup
	Dur  string
	// At is the clock time the task first went into the part.
	At    string
	Head  string
	Steps []stepView
}

// head words a part's state and time, such as "Set up done in 31s" or "Agent running for 3m 48s".
func (p partView) head() string {
	switch p.Mark {
	case domain.GroupRunning:
		return "running for " + p.Dur
	case domain.GroupFailed:
		return "failed in " + p.Dur
	case domain.GroupCancelled:
		return "stopped after " + p.Dur
	case domain.GroupDone, domain.GroupQueued:
	}
	return "done in " + p.Dur
}

// partsOf lists the parts the task has reached, each with its steps.
func partsOf(t domain.Task, tl *timeline, now time.Time) []partView {
	var out []partView
	for _, key := range partKeys {
		if !tl.reached(key) {
			continue
		}
		p := partView{Key: key, Name: partNames[key], Mark: tl.markOf(key), Dur: words(tl.total(key, now)), At: clockAt(tl.began(key))}
		p.Head = p.head()
		switch key {
		case partSetup:
			p.Steps = setupSteps(t, tl, p.Mark, tl.until(key, now))
		case partReview:
			p.Steps = reviewSteps(t, tl, p.Mark, tl.until(key, now))
		case partAnswer:
			p.Steps = answerSteps(tl, p.Mark, now)
		}
		out = append(out, p)
	}
	return out
}

// marker is where a step ends. A step whose own marker is missing ends where the next step's does, since a step
// that a later one follows has been passed.
type marker struct {
	name  string
	end   time.Time
	lines func() []string
}

// stepsOf draws the steps from their markers. A step is done once its end is known, running while it is the first
// step with no end and the part is running, failed or cancelled at that step when the part ended there, and
// pending after it.
func stepsOf(start time.Time, marks []marker, partMark domain.StateGroup, now time.Time) []stepView {
	out := make([]stepView, len(marks))
	from := start
	reachedOpen := false
	for i, m := range marks {
		end := firstEnd(marks[i:])
		s := stepView{Name: m.name, Mark: markPending}
		switch {
		case !end.IsZero():
			s.Mark, s.Dur, s.At = domain.GroupDone, lasted(from, end), clockAt(from)
			from = end
		case !reachedOpen:
			reachedOpen = true
			s.Mark, s.Dur, s.At = partMark, lasted(from, now), clockAt(from)
		}
		if s.Mark != markPending {
			s.Log = m.lines()
		}
		out[i] = s
	}
	return out
}

func firstEnd(marks []marker) time.Time {
	for _, m := range marks {
		if !m.end.IsZero() {
			return m.end
		}
	}
	return time.Time{}
}

func setupSteps(t domain.Task, tl *timeline, partMark domain.StateGroup, now time.Time) []stepView {
	marks := []marker{{"Wait for a host", tl.picked, func() []string { return waitLines(t, tl) }}}
	marks = append(marks, startSteps(tl)...)
	if n, ok := tl.notes[domain.PhaseResumed]; ok {
		marks = append(marks, marker{resumedStepName, n.at, func() []string { return lines(n.detail) }})
	}
	failed := map[string]bool{}
	for _, r := range treeRepos(t) {
		c := tl.checkouts[t.Layout().Dir(r)]
		marks = append(marks, marker{"Check out " + string(r.Path), c.at, c.lines})
		failed["Check out "+string(r.Path)] = c.failed != ""
	}
	if done, ok := tl.notes[domain.PhaseSetup]; ok {
		marks = append(marks, marker{setupStepName, done.at, func() []string { return lines(done.detail) }})
	} else if live, ok := tl.notes[domain.PhaseSetupRunning]; ok {
		marks = append(marks, marker{setupStepName, time.Time{}, func() []string { return lines(live.detail) }})
	}
	marks = append(marks, marker{"Send the prompt", orTime(tl.notes[domain.PhasePrompt].at, tl.up), func() []string { return promptLines(t, tl.names) }})
	// The desk fetches the skills once its session has started, so their note follows the prompt's.
	if n, ok := tl.notes[domain.PhaseSkillsPlaced]; ok {
		marks = append(marks, marker{"Place the skills", n.at, func() []string { return lines(n.detail) }})
	}
	steps := stepsOf(tl.queued, marks, partMark, now)
	for i, s := range steps {
		if failed[s.Name] {
			steps[i].Mark = domain.GroupFailed
		}
	}
	return withCopies(tl, withGitCache(t, tl, steps))
}

// treeRepos are the repositories the task has a work tree of: the run repository alone before per-repository trees.
func treeRepos(t domain.Task) []domain.Repo {
	if t.Layout() == domain.LayoutPerRepo {
		return t.Prefetched()
	}
	return []domain.Repo{t.Repo}
}

// withGitCache puts the runner's git cache line in a step of its own under the checkout step. The line carries its own
// times, so the step has none, and a step is the only place a failed mark can sit.
func withGitCache(t domain.Task, tl *timeline, steps []stepView) []stepView {
	n, ok := tl.notes[domain.PhaseGitCache]
	if !ok || n.detail == "" {
		return steps
	}
	s := stepView{Name: gitCacheStepName, Mark: domain.GroupDone, Log: strings.Split(domain.GitCacheLine(n.detail), "\n")}
	if domain.GitCacheDetailFailed(n.detail) {
		s.Mark = domain.GroupFailed
	}
	for i, st := range steps {
		if st.Name == "Check out "+string(t.Repo.Path) {
			return slices.Insert(steps, i+1, s)
		}
	}
	return append(steps, s)
}

// withCopies puts a step for each copy-ready note after the last check-out step and the git cache step, in the order the
// notes came. The step is named for the repository, carries the note's time as its duration in the form the other steps
// use, and has the note's text as its log. It has no clock time, so no other step's time moves.
func withCopies(tl *timeline, steps []stepView) []stepView {
	at := len(steps)
	for i, st := range steps {
		if strings.HasPrefix(st.Name, "Check out ") || st.Name == gitCacheStepName {
			at = i + 1
		}
	}
	var copies []stepView
	for _, n := range tl.copies {
		s := stepView{Name: "Copy of " + n.Repo, Mark: domain.GroupDone, Log: []string{n.Text}}
		if n.Timed {
			s.Dur = words(n.Took)
		}
		copies = append(copies, s)
	}
	return slices.Insert(steps, at, copies...)
}

// startSteps are the steps of starting the desk and Box. A runner that tells them as it goes gives a note for each, so
// the page shows each pull, the containers, and when the Box and the desk were ready. An older one gave its notes
// together at the end, which make one step.
func startSteps(tl *timeline) []marker {
	if _, told := tl.notes[domain.PhaseStarted]; !told && len(tl.pulls) == 0 {
		ready := latest(tl.notes[domain.PhaseDesk].at, tl.notes[domain.PhaseBox].at, tl.notes[domain.PhaseSettings].at)
		return []marker{{startName(tl), ready, func() []string { return append(warmLines(tl.notes), readyLines(tl)...) }}}
	}
	var marks []marker
	for _, p := range tl.pulls {
		marks = append(marks, marker{"Pull " + p.image, p.ended, func() []string { return pullLines(p) }})
	}
	marks = append(marks, marker{"Start the containers", tl.notes[domain.PhaseStarted].at, func() []string { return append(warmLines(tl.notes), containerLines(tl)...) }})
	if box, ok := tl.notes[domain.PhaseBox]; ok {
		marks = append(marks, marker{"Box ready", box.at, func() []string { return noteLine(box) }})
	}
	return append(marks, marker{"Desk ready", tl.notes[domain.PhaseDesk].at, func() []string { return noteLine(tl.notes[domain.PhaseDesk]) }})
}

// startName names the one start step for what came up: a lazy start makes no Box.
func startName(tl *timeline) string {
	if _, box := tl.notes[domain.PhaseBox]; box {
		return "Start desk and Box"
	}
	return "Start the desk"
}

// warmLines is the line that says which warm state the Box starts from, or why it starts cold, then a failure's full
// reason when the line had to cut it.
func warmLines(notes map[string]note) []string {
	if n, ok := notes[domain.PhaseWarm]; ok && n.detail != "" {
		return strings.Split(n.detail, "\n")
	}
	return nil
}

// memoryLines is the line that says whether the Box's memory guard is on and what its commands may use, or why it is off.
func memoryLines(notes map[string]note) []string {
	if n, ok := notes[domain.PhaseMemory]; ok && n.detail != "" {
		return []string{"Memory guard " + n.detail + "."}
	}
	return nil
}

func movedLines(notes map[string]note) []string {
	if n, ok := notes[domain.PhaseMoved]; ok && n.detail != "" {
		return []string{"Moved to another node; " + n.detail + "."}
	}
	return nil
}

func oomLines(notes map[string]note) []string {
	if n, ok := notes[domain.PhaseOutOfMemory]; ok && n.detail != "" {
		return []string{"Out of memory: " + n.detail + "."}
	}
	return nil
}

func diskLines(notes map[string]note) []string {
	if n, ok := notes[domain.PhaseDisk]; ok && n.detail != "" {
		return []string{"Disk " + n.detail + "."}
	}
	return nil
}

// containerLines is empty after a pull, whose own steps show it, and says so when the start pulled nothing, so the step
// is not an empty log that reads as missing.
func containerLines(tl *timeline) []string {
	if len(tl.pulls) > 0 {
		return nil
	}
	return []string{"images already on the host"}
}

// pullLines says how long a pull took, or since when it has been under way, which is all a person waiting on it needs.
func pullLines(p pull) []string {
	if p.ended.IsZero() {
		return []string{"pulling since " + clock(p.began)}
	}
	return []string{"took " + p.took}
}

func noteLine(n note) []string {
	if n.text == "" {
		return nil
	}
	return []string{n.text}
}

// waitLines say when the task was queued, why a machine with a free slot left it, and which machine picked it.
func waitLines(t domain.Task, tl *timeline) []string {
	out := []string{"queued at " + clock(tl.queued)}
	for _, phase := range []string{domain.PhaseQueuedBehind, domain.PhaseLowMemory, domain.PhaseLowCPU, domain.PhaseQueuedForRunner, domain.PhaseQueuedForMachine} {
		if n, ok := tl.notes[phase]; ok {
			out = append(out, n.text)
		}
	}
	if !tl.picked.IsZero() {
		out = append(out, "picked by "+string(t.Runner)+" at "+clock(tl.picked))
	}
	return out
}

func readyLines(tl *timeline) []string {
	var out []string
	for _, phase := range []string{domain.PhaseDesk, domain.PhaseBox, domain.PhaseSettings} {
		if n, ok := tl.notes[phase]; ok {
			out = append(out, n.text)
		}
	}
	return out
}

func promptLines(t domain.Task, n personNames) []string {
	from := "typed by " + n.label(t.StartedBy)
	switch {
	case t.Prepare != nil:
		from = "from moor's Prepare prompt"
	case t.Spec != nil:
		from = "from " + t.Spec.File
	}
	return append([]string{from, ""}, lines(t.Prompt)...)
}

func reviewSteps(t domain.Task, tl *timeline, partMark domain.StateGroup, now time.Time) []stepView {
	first := tl.published[0]
	var next time.Time
	if len(tl.published) > 1 {
		next = tl.published[1].at
	}
	marks := []marker{
		{"Send the review prompt", tl.notes[domain.PhaseReview].at, func() []string { return reviewLines(t, first) }},
		{"Wait for the next publish", next, func() []string { return nextPublishLines(tl) }},
	}
	return stepsOf(first.at, marks, partMark, now)
}

func reviewLines(t domain.Task, first published) []string {
	from := "from the saved task"
	if t.Spec != nil {
		from = "from " + t.Spec.File
	}
	return append([]string{from + ", after " + first.Name() + " at " + hhmm(first.at), ""}, lines(t.ReviewPrompt)...)
}

func nextPublishLines(tl *timeline) []string {
	if len(tl.published) < 2 {
		return nil
	}
	p := tl.published[1]
	return []string{"published " + p.Name() + " at " + hhmm(p.at)}
}

// answerSteps has one step for each answer posted, and a running one while the next is still being posted.
func answerSteps(tl *timeline, partMark domain.StateGroup, now time.Time) []stepView {
	var out []stepView
	for _, d := range tl.delivered {
		out = append(out, stepView{
			Name: "Comment on " + d.Target, Mark: domain.GroupDone, Dur: lasted(tl.answerStart(d.at), d.at), At: clockAt(tl.answerStart(d.at)),
			Log: []string{d.Target + ", answer for " + tl.versionName(d.Version) + " at " + clock(d.at), "id " + d.ExternalID},
			URL: d.url,
		})
	}
	if n, ok := tl.notes[domain.PhasePicturesFailed]; ok && len(out) > 0 {
		last := &out[len(out)-1]
		last.Log = append(last.Log, "Pictures show as links: "+n.detail)
	}
	if partMark != domain.GroupDone || len(out) == 0 {
		out = append(out, stepView{Name: "Post the answer", Mark: partMark, Dur: words(tl.lastStay(partAnswer, now)), Log: tl.unposted})
	}
	return out
}

func latest(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func orTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	return a
}
