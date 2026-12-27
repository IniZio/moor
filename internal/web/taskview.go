package web

import (
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// rowView is a task as one row of the list shows it. Who is the person or event that started it.
type rowView struct {
	ID    string
	Href  string
	Group domain.StateGroup
	Title string
	Spec  string
	Who   string
	Repo  string
	Age   string
	// Chips are the outputs after the title, Wait the reason a queued task waits, and Draft the spec a draft tries.
	Chips []chipView
	Wait  string
	Draft string
	// Took is how long an ended task ran.
	Took string
	// Page is the newest result version the task published, zero for none.
	Page int
	// Asking is a task that waits on an answer to a question, and Asked that the viewer is among those it went to.
	Asking, Asked bool
	// Idle is a threaded task whose agent's turn ended with no question open, which a message wakes.
	Idle bool
	// Parent is the task that started this one, and ParentSaved its saved task's name. Under says the row is drawn under
	// that task, which is among the rows; From says where a row whose starter is not among them came from.
	Parent, ParentSaved string
	Under               bool
	From                string
}

// needsYou tells a task that holds for the viewer: a running task whose agent shows a prompt only a person can answer,
// or a task that waits on a question sent to the viewer. A question sent to others leaves it Waiting.
func (r rowView) needsYou() bool {
	return r.Asked || r.Group == groupWaiting && r.Wait == waitShort[domain.WaitPerson]
}

// glyph is the status glyph a row draws, in herdr's words: the one that means the person comes first, then the
// states in between and the ends.
func (r rowView) glyph() string {
	switch {
	case r.needsYou():
		return "needs"
	case r.Asking, r.Group == groupWaiting, r.Group == domain.GroupQueued && r.Wait != "":
		return "slot"
	case r.Idle:
		return "asleep"
	}
	switch r.Group {
	case domain.GroupRunning:
		return "working"
	case domain.GroupDone:
		return "done"
	case domain.GroupFailed:
		return "failed"
	case domain.GroupCancelled:
		return "closed"
	case domain.GroupQueued:
		return "queued"
	}
	return "queued"
}

// stateWord names the state in words, for the glyph's label.
func (r rowView) stateWord() string {
	if r.needsYou() {
		return "Needs you"
	}
	switch {
	case r.Asking:
		return pills[groupWaiting].Word
	case r.Idle:
		return idleWord
	}
	return pills[r.Group].Word
}

// outcome is the line after the title, which says where the task stands: how long an ended task ran, and for the rest
// the state in words.
func (r rowView) outcome() string {
	switch {
	case r.Group == domain.GroupDone && r.Took != "":
		return "Done in " + r.Took
	case r.Group == domain.GroupFailed && r.Took != "":
		return "Failed after " + r.Took
	}
	return r.stateWord()
}

// capital puts the first letter of s in upper case, so a reason reads as a sentence.
func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// pills say a task's state in words, with the tone that colours the pill.
var pills = map[domain.StateGroup]struct {
	Tone pillTone
	Word string
}{
	domain.GroupQueued: {toneNeutral, "Queued"}, domain.GroupRunning: {toneRun, "Running"}, domain.GroupDone: {toneOK, "Done"},
	domain.GroupFailed: {toneBad, "Failed"}, domain.GroupCancelled: {toneNeutral, "Stopped"}, groupWaiting: {toneWarn, "Waiting"},
}

// idleWord is the state of an idle threaded task, live and waiting for no answer.
const idleWord = "Idle"

// taskTitle is the first line of a plain prompt, or the name of the spec that started the task.
func taskTitle(t domain.Task) string {
	if t.Spec != nil {
		return string(t.Spec.Name)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
	return strings.TrimSpace(line)
}

// whoOf names who started a task: the person, or the source of the event.
func whoOf(t domain.Task, n personNames) string {
	if source, byEvent := t.StartedBy.Event(); byEvent {
		return string(source) + " event"
	}
	return n.label(t.StartedBy)
}

func rowOf(it domain.TaskListing, now time.Time, n personNames) rowView {
	t := it.Task
	r := rowView{
		ID: string(t.ID), Href: "/tasks/" + string(t.ID), Group: t.State.Group(), Title: taskTitle(t),
		Who: whoOf(t, n), Repo: string(t.Repo.Path), Age: ago(now, t.CreatedAt),
	}
	if t.Spec != nil {
		r.Spec = string(t.Spec.Name)
	}
	r.Asking, r.Idle = t.WaitsForPerson(), t.Idle()
	r.Chips, r.Draft, r.Page = chipsOf(it), draftOf(t), it.Page
	if g := r.Group; (g == domain.GroupDone || g == domain.GroupFailed) && !t.EndedAt.IsZero() {
		r.Took = lasted(t.CreatedAt, t.EndedAt)
	}
	return r
}

func endOf(t domain.Task, now time.Time) time.Time {
	if t.EndedAt.IsZero() {
		return now
	}
	return t.EndedAt
}

// ago words the time since t as 12m ago, 2h ago or 3d ago.
func ago(now, t time.Time) string {
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// lasted words the time between two instants as 40s, 9m 41s, 1h 05m or 2d 03h.
func lasted(from, to time.Time) string { return words(to.Sub(from)) }

// words words a length of time as lasted does.
func words(d time.Duration) string {
	secs := int(max(d, 0).Round(time.Second).Seconds())
	switch {
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm %02ds", secs/60, secs%60)
	case secs < 86400:
		return fmt.Sprintf("%dh %02dm", secs/3600, secs%3600/60)
	}
	return fmt.Sprintf("%dd %02dh", secs/86400, secs%86400/3600)
}

func countText(n int) string {
	if n == 1 {
		return "1 task"
	}
	return fmt.Sprintf("%d tasks", n)
}
