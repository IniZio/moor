package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheMessageBoxIsAFormOnlyWhereTheTaskCanTakeAMessage(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	keptTask := domain.Task{State: domain.Done, EndedAt: now.Add(-time.Hour), KeepUntil: now.Add(23 * time.Hour)}
	goneTask := domain.Task{State: domain.Done, EndedAt: now.Add(-48 * time.Hour), KeepUntil: now.Add(-24 * time.Hour)}
	containers := func(task domain.Task) string { return containersLine(task, false, now, "") }
	const readOnly = "You can read example-org/shop-web but not push to it, so you cannot start tasks on it."
	for name, c := range map[string]struct {
		task domain.Task
		view runView
		want messageMode
		say  []string
	}{
		"a running task":                       {domain.Task{State: domain.Running}, runView{}, messageForm, []string{"Message the agent"}},
		"a running task waiting":               {domain.Task{State: domain.Running}, runView{WaitsFor: &waitView{Kind: domain.WaitModelLimit}}, messageForm, []string{"It reads it when the wait ends."}},
		"a done task kept":                     {keptTask, runView{Containers: containers(keptTask)}, messageForm, []string{"It starts again where it stopped.", "Containers kept until Dec 1, 11:00</span>"}},
		"a done task kept for good":            {domain.Task{State: domain.Done}, runView{}, messageForm, []string{"It starts again where it stopped."}},
		"a done task removed":                  {goneTask, runView{Containers: containers(goneTask), ContainersGone: containersGone(goneTask, false, now)}, messageGone, []string{"Containers were removed. Re-run starts it again with the same input."}},
		"a cancelled task":                     {domain.Task{State: domain.Cancelled}, runView{}, messageGone, []string{"Containers were removed."}},
		"a superseded task":                    {domain.Task{State: domain.Superseded}, runView{}, messageGone, []string{"Containers were removed."}},
		"a failed task":                        {domain.Task{State: domain.Failed}, runView{}, messageNone, nil},
		"a task in the queue":                  {domain.Task{State: domain.Waiting}, runView{}, messageNone, nil},
		"a task starting":                      {domain.Task{State: domain.Starting}, runView{}, messageNone, nil},
		"a task delivering":                    {domain.Task{State: domain.Delivering}, runView{}, messageNone, nil},
		"a read-only person on a running task": {domain.Task{State: domain.Running}, runView{Locked: readOnly}, messageLocked, []string{readOnly}},
		"a read-only person on a failed task":  {domain.Task{State: domain.Failed}, runView{Locked: readOnly}, messageLocked, []string{readOnly}},
	} {
		v := c.view
		v.Row.ID = "9"
		v.Message = messageOf(c.task, v)
		if v.Message.Mode != c.want {
			t.Errorf("%s: mode %q, want %q", name, v.Message.Mode, c.want)
			continue
		}
		checkBox(t, name, v, c.say)
	}
}

// checkBox draws the box of v and looks for what it says. A box with nothing to say draws nothing, and only a
// form box holds a form.
func checkBox(t *testing.T, name string, v runView, say []string) {
	t.Helper()
	var html strings.Builder
	if err := messageBox(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if v.Message.Mode == messageNone && html.Len() != 0 {
		t.Errorf("%s: drew %s", name, html.String())
	}
	for _, s := range say {
		if !strings.Contains(html.String(), s) {
			t.Errorf("%s: box lacks %q: %s", name, s, html.String())
		}
	}
	if hasForm := strings.Contains(html.String(), "<form"); hasForm != (v.Message.Mode == messageForm) {
		t.Errorf("%s: form drawn = %v: %s", name, hasForm, html.String())
	}
}

func TestAGoneRowOffersReRunOnlyWhereTheTaskCanBeRunAgain(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Message: messageView{Mode: messageGone, Placeholder: goneNote}}
	draw := func() string {
		var html strings.Builder
		if err := messageBox(v).Render(context.Background(), &html); err != nil {
			t.Fatal(err)
		}
		return html.String()
	}
	if got := draw(); strings.Contains(got, "Re-run</button>") {
		t.Errorf("a row with no Re-run action drew the button: %s", got)
	}
	v.Actions.Rerun = true
	if got := draw(); !strings.Contains(got, `name="harness"`) || !strings.Contains(got, `hx-include="previous .harness"`) {
		t.Errorf("the Re-run beside a gone row takes no harness: %s", got)
	}
	if got := draw(); !strings.Contains(got, `hx-post="/api/tasks/9/retry"`) || !strings.Contains(got, "Re-run</button>") {
		t.Errorf("a row with the Re-run action lacks the button: %s", got)
	}
}
