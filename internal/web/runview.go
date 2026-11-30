package web

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

// factsView is the started-by card: who started the task and how, its state, its length and what it checked out.
type factsView struct {
	Started string
	Detail  string
	// DetailURL links Detail, which only an event's source gives.
	DetailURL string
	State     string
	Dur       string
	Ref       string
	Commit    string
}

type failView struct {
	Part   string
	Key    string
	Reason string
}

type resultView struct {
	Name string
	Line string
	At   string
	URL  string
	// Summary is the summary drawn as HTML by summaryHTML, and is empty when the version has none.
	Summary string
}

type versionView struct {
	Name string
	URL  string
	At   string
	Note string
	// Withdrawn draws the name struck through, with no link, and Note says by which version and why.
	Withdrawn bool
}

type answerView struct {
	Text string
	At   string
	// URL is the posted comment on its forge, and is empty when the source gives none.
	URL string
}

// actionsView says which buttons the header shows.
type actionsView struct {
	Cancel bool
	End    bool
	Rerun  bool
}

// runView is everything the Run page draws, built from the task row and its event rows alone.
type runView struct {
	Page    page
	Row     rowView
	Actions actionsView
	Active  string
	Parts   []partView
	Facts   factsView
	Fail    *failView
	Result  *resultView
	Waiting bool
	Earlier []versionView
	Answer  *answerView
	Blocked blockedView
	HasSpec bool
	SpecRef string
	// SpecURL is the spec file in the team's home at the commit the task used, and is empty when there is no page for it.
	SpecURL string
	// SettingsHref opens Settings with History at the version the task ran under, or plain Settings when it told none.
	SettingsHref string
	// AtCommit is the short home commit the spec was read at, after the spec's name, and is empty without one.
	AtCommit string
	LastSeq  int64
	// Subject names what an event is about, such as "pull request #90", and is empty without an event.
	Subject string
	// Offline says the task's machine is offline, and is empty while it is not.
	Offline string
	// WaitsFor says what a waiting task waits for, and is nil when it is not waiting or nothing holds it back.
	WaitsFor *waitView
	// Containers is the line that says how long a finished task's containers are kept, or that they are removed.
	Containers string
	// Ended says how a done task ended when its last answer was in the session, and is empty otherwise.
	Ended string
}

// waitView is the one line that says what a waiting task waits for. Tasks are the ones holding the slots, which the
// page links, and the line ends with them and a full stop.
type waitView struct {
	Kind  domain.WaitKind
	Text  string
	Tasks []string
}

// waitViewOf words w, or gives nil when nothing holds the task back.
func waitViewOf(w domain.Wait) *waitView {
	switch w.Kind {
	case domain.WaitNoMachine:
		return &waitView{Kind: w.Kind, Text: "Waiting for a machine. No machine is linked."}
	case domain.WaitDraining:
		return &waitView{Kind: w.Kind, Text: "Waiting for a machine. Every machine is draining and takes no new tasks."}
	case domain.WaitSlotsTaken:
		v := &waitView{Kind: w.Kind, Text: "Waiting for a free slot. Every machine's slots are taken."}
		if len(w.Holders) > 0 {
			v.Text = "Waiting for a free slot. Every machine's slots are taken by"
			for _, id := range w.Holders {
				v.Tasks = append(v.Tasks, string(id))
			}
		}
		return v
	}
	return nil
}

// waitLine draws the line with a link on each task. It writes the markup itself, since a template puts a space
// around every expression, which would split a task from the comma after it.
func waitLine(v waitView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		var b strings.Builder
		b.WriteString(html.EscapeString(v.Text))
		for i, id := range v.Tasks {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(" ")
			b.WriteString(`<a class="lnk" href="/tasks/` + url.PathEscape(id) + `">#` + html.EscapeString(id) + "</a>")
		}
		if len(v.Tasks) > 0 {
			b.WriteString(".")
		}
		_, err := io.WriteString(w, b.String())
		return err //nolint:wrapcheck // the writer's own error
	})
}

// Line is the view as one plain line, for the JSON.
func (v waitView) Line() string {
	if len(v.Tasks) == 0 {
		return v.Text
	}
	ids := make([]string, len(v.Tasks))
	for i, id := range v.Tasks {
		ids[i] = "#" + id
	}
	return v.Text + " " + strings.Join(ids, ", ") + "."
}

// offlineNote tells a person what ends the wait of a live task whose machine is offline.
func offlineNote(t domain.Task, m domain.Machine, now time.Time) string {
	if (t.State != domain.Starting && t.State != domain.Running) || m.State(now) != domain.MachineOffline {
		return ""
	}
	note := "Machine " + displayName(m) + " is offline"
	if !m.HeardAt.IsZero() {
		note += " since " + when(m.HeardAt)
	}
	return note + ". The task carries on when it returns, or fails at its time limit."
}

// containersLine says what the portal does with a done or failed task's containers: they are kept until a time so
// the person can steer it, or they are gone and only a new run goes on. newer says a newer run of the same work
// exists, and box is the phase of the task's latest Box note, which a kept done task's line leads with. A task still
// running, or with no end to its window, gets no line.
func containersLine(t domain.Task, newer bool, now time.Time, box string) string {
	until := t.KeptUntil(newer)
	switch {
	case !t.Ended() || until.IsZero():
		return ""
	case !t.Kept(now, newer):
		return "Containers removed " + when(until) + ". Re-run to continue."
	}
	kept := "Containers kept until " + when(until) + " for follow-up."
	switch {
	case t.State != domain.Done:
		return kept
	case box == domain.PhaseBoxStopped:
		return "Box stopped. It starts again when you send a message. " + kept
	case box == domain.PhaseBoxStarting:
		return "Starting the Box again for a message. " + kept
	}
	return kept
}

// boxOf is the phase of the latest note that stopped or started the task's Box, empty when none did.
func boxOf(rows []domain.EventRow) string {
	box := ""
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseBoxStopped || phase == domain.PhaseBoxStarting {
			box = phase
		}
	}
	return box
}

func atCommit(c domain.Commit) string {
	if c == "" {
		return ""
	}
	return " at " + c.Short()
}

func repoLine(v runView) string {
	if v.Subject == "" {
		return v.Row.Repo
	}
	return v.Row.Repo + ", " + v.Subject
}

// part finds the part a page shows, if the task has reached it.
func (v runView) part(key string) (partView, bool) {
	for _, p := range v.Parts {
		if p.Key == key {
			return p, true
		}
	}
	return partView{}, false
}

func (v runView) has(key string) bool {
	_, ok := v.part(key)
	return ok
}

func (v runView) partOf(key string) partView {
	p, _ := v.part(key)
	return p
}

// buildRun draws the Run page of a task from its row and the event rows in seq order. now is the instant that
// a part still running counts up to.
func buildRun(t domain.Task, rows []domain.EventRow, now time.Time) runView {
	return buildRunWith(t, rows, now, runLinks{})
}

// runLinks are the addresses only a forge's adapter can make. A page built without them names what it would link.
type runLinks struct {
	// answer is the posted comment of a delivery, and gives nothing when the source cannot link it.
	answer func(domain.DeliveredData) string
}

func buildRunWith(t domain.Task, rows []domain.EventRow, now time.Time, links runLinks) runView {
	tl := readTimeline(t, rows)
	if links.answer != nil {
		for i := range tl.delivered {
			tl.delivered[i].url = links.answer(tl.delivered[i].DeliveredData)
		}
	}
	v := runView{
		Row:     rowOf(domain.TaskListing{Task: t}, now),
		Actions: actionsOf(t),
		Parts:   partsOf(t, tl, now),
		Facts:   factsOf(t, tl, now),
		HasSpec: t.Spec != nil,

		SettingsHref: settingsHref(tl),
	}
	if t.Spec != nil {
		v.SpecRef = t.Spec.File
		v.AtCommit = atCommit(t.HomeCommit)
	}
	if n := len(rows); n > 0 {
		v.LastSeq = rows[n-1].Seq
	}
	v.Fail = failOf(t, tl)
	v.Result, v.Earlier = resultOf(t, tl)
	v.Waiting = v.Result == nil && t.State.Live() && t.State != domain.Waiting
	v.Answer = answerOf(tl)
	if t.State == domain.Done && tl.endReason == domain.ReasonAnsweredInSession {
		v.Ended = "Answered in the session; no new version."
	}
	return v
}

func actionsOf(t domain.Task) actionsView {
	return actionsView{
		Cancel: t.State.Live(),
		End:    t.Event == nil && t.State == domain.Running,
		Rerun:  (t.Event == nil || t.RunByHand()) && t.State == domain.Failed,
	}
}

func factsOf(t domain.Task, tl *timeline, now time.Time) factsView {
	f := factsView{State: stateName(t.State), Dur: lasted(t.CreatedAt, endOf(t, now)), Started: startedLabel(t, now), Detail: startedDetail(t)}
	if n, ok := tl.notes[domain.PhaseCheckout]; ok {
		if ref, commit, found := strings.Cut(n.detail, " at "); found {
			f.Ref, f.Commit = ref, commit
		} else {
			f.Ref = n.detail
		}
	} else if t.Commit != "" {
		f.Commit = string(t.Commit)
	}
	return f
}

func stateName(s domain.State) string {
	name := []rune(s.String())
	name[0] = unicode.ToUpper(name[0])
	return string(name)
}

// startedLabel is the first fact's head, such as "Started by Mia 4m ago". A task an event started says which kind.
func startedLabel(t domain.Task, now time.Time) string {
	by := t.StartedBy
	if rest, ok := strings.CutPrefix(t.StartedBy, domain.EventStarterPrefix); ok {
		by = "a " + rest + " event"
		if rest == "schedule" {
			by = "a schedule"
		}
	}
	return "Started by " + by + " " + ago(now, t.CreatedAt)
}

func startedDetail(t domain.Task) string {
	switch {
	case t.Spec == nil:
		return "from a prompt"
	case t.Event != nil && t.Event.Source == "schedule":
		return string(t.Spec.Name)
	case strings.HasPrefix(t.StartedBy, domain.EventStarterPrefix):
		return string(t.Spec.Name) + ", " + string(t.Event.Group)
	}
	return "Run of " + string(t.Spec.Name)
}

func failOf(t domain.Task, tl *timeline) *failView {
	if t.State != domain.Failed {
		return nil
	}
	key := tl.endedIn
	if key == "" {
		key = partAgent
	}
	return &failView{Part: partNames[key], Key: key, Reason: t.Failure}
}

// resultOf reads the newest version as the result, and the others as the earlier versions, newest first.
func resultOf(t domain.Task, tl *timeline) (*resultView, []versionView) {
	n := len(tl.published)
	if n == 0 {
		return nil, nil
	}
	last := tl.published[n-1]
	res := &resultView{Name: "v" + strconv.Itoa(last.Version), Line: last.Line, At: hhmm(last.at), URL: safeURL(last.EntryURL)}
	res.Summary = summaryHTML(last.Summary, res.URL)
	withdrawn := withdrawnNotes(tl)
	var earlier []versionView
	for i := n - 2; i >= 0; i-- {
		p := tl.published[i]
		ev := versionView{Name: "v" + strconv.Itoa(p.Version), URL: safeURL(p.EntryURL), At: hhmm(p.at)}
		if tl.reviewBefore(t, p) {
			ev.Note = "before the review"
		}
		if note, ok := withdrawn[p.Version]; ok {
			ev.URL, ev.Note, ev.Withdrawn = "", note, true
		}
		earlier = append(earlier, ev)
	}
	return res, earlier
}

// withdrawnNotes says, for each withdrawn version, which version withdrew it and why. The first withdrawal holds.
func withdrawnNotes(tl *timeline) map[int]string {
	notes := map[int]string{}
	for _, p := range tl.published {
		for _, w := range p.Withdrew {
			if _, seen := notes[w.Version]; !seen {
				notes[w.Version] = "withdrawn by v" + strconv.Itoa(p.Version) + ": " + w.Reason
			}
		}
	}
	return notes
}

// safeURL keeps a result page's address when it is a web address or a path on this site, and gives nothing for
// any other, since an agent chose it and a page must not link a script or a local file.
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch {
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
		return raw
	case u.Scheme == "" && u.Host == "" && strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//"):
		return raw
	}
	return ""
}

func answerOf(tl *timeline) *answerView {
	n := len(tl.delivered)
	if n == 0 {
		return nil
	}
	d := tl.delivered[n-1]
	verb := "posted"
	if n > 1 {
		verb = "edited"
	}
	return &answerView{Text: "Commented on " + d.Target, At: verb + " " + hhmm(d.at), URL: d.url}
}

// settingsHref opens Settings with History at the version the settings note names, such as "v4, 5 rules".
func settingsHref(tl *timeline) string {
	detail := tl.notes[domain.PhaseSettings].detail
	digits, ok := strings.CutPrefix(detail, "v")
	if ok {
		digits, _, _ = strings.Cut(digits, ",")
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			return "/settings?version=" + strconv.Itoa(n)
		}
	}
	return "/settings"
}
