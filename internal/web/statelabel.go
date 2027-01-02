package web

import (
	"context"
	"html"
	"io"
	"net/url"
	"unicode"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// stateLabel is the state as the page says it: a task stopped for any cause is Stopped, and every other state its own
// name.
func stateLabel(t domain.Task) string {
	switch {
	case t.State.Group() == domain.GroupCancelled:
		return pills[domain.GroupCancelled].Word
	case t.State == domain.Waiting && t.Awaits == domain.AwaitsIdle && t.CommandRuns():
		return domain.CommandRunsWords
	case t.CutAtLimit():
		return domain.CutWords
	case t.Idle():
		return idleWord
	}
	return stateName(t.State)
}

func stateName(s domain.State) string {
	name := []rune(s.String())
	name[0] = unicode.ToUpper(name[0])
	return string(name)
}

// stopRow is the Activity line that says why a task stopped before its agent started: a revoked machine, a new Box image, or a newer
// task that replaced it while it was queued or starting. It is nil otherwise, since the agent's own line then says how
// it stopped.
func (v runView) stopRow() *ledgerRow {
	var s stepView
	switch {
	case v.Stop == stopRevoked:
		s.Name = "Stopped: host revoked"
	case v.Stop == stopImage && !v.has(partAgent):
		s.Name = "Stopped: Box image changed"
	case v.Stop == stopReplaced && !v.has(partAgent):
		s = v.replaced("Stopped:")
	default:
		return nil
	}
	s.Mark, s.At = domain.GroupCancelled, v.StopAt
	return &ledgerRow{Part: "end", Step: s}
}

// stopOnAgent puts the cause on the agent's line of a task a newer task replaced while its agent worked, so Activity
// has one stop line.
func (v runView) stopOnAgent(s stepView) stepView {
	if v.Stop != stopReplaced || s.Mark != domain.GroupCancelled {
		return s
	}
	r := v.replaced(s.Name + ":")
	r.Mark, r.At = s.Mark, s.At
	return r
}

// replaced is a step that says lead, then which task replaced this one, linked, or a newer task when none is known.
func (v runView) replaced(lead string) stepView {
	if v.ReplacedBy == "" {
		return stepView{Name: lead + " replaced by a newer task", Log: []string{"A newer task replaced it."}}
	}
	return stepView{Name: lead + " replaced by", Task: v.ReplacedBy, Log: []string{"#" + v.ReplacedBy + " replaced it."}}
}

// replacedLine is the end of the thread's last line for a replaced task, with the task that replaced it linked. It
// writes the markup itself, since a template puts a space around every expression, which would split the task from the
// comma after it.
func replacedLine(v runView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		line := "A newer task replaced it."
		if v.ReplacedBy != "" {
			line = `A newer task, <a id="replaced-by" class="` + lnkClass + `" href="/tasks/` + url.PathEscape(v.ReplacedBy) + `">#` +
				html.EscapeString(v.ReplacedBy) + "</a>, replaced it."
		}
		_, err := io.WriteString(w, line)
		return err //nolint:wrapcheck // the writer's own error
	})
}

// stepName is a step's name, then the task it names, linked.
func stepName(s stepView) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		out := html.EscapeString(s.Name)
		if s.Task != "" {
			out += ` <a class="` + lnkClass + `" href="/tasks/` + url.PathEscape(s.Task) + `">#` + html.EscapeString(s.Task) + "</a>"
		}
		_, err := io.WriteString(w, out)
		return err //nolint:wrapcheck // the writer's own error
	})
}

// markStop reads why the task stopped and when, and the revision of the task that replaced it.
func (v *runView) markStop(t domain.Task, tl *timeline) {
	v.Stop, v.StopAt = tl.stopped(), clockAt(t.EndedAt)
	if v.Stop == stopReplaced {
		v.replacedRev, _ = task.SupersededBy(tl.endReason)
	}
}
