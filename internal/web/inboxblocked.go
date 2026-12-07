package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

type blockedChoice struct {
	Action, Label string
	Primary       bool
}

// fillBlocked sets the card of a task's blocked requests from the first one waiting, with the choices the person may use.
func fillBlocked(ctx context.Context, c *inboxCard, it domain.InboxItem) {
	t, b := it.Task, it.Blocked[0]
	c.Head = "Allow " + domain.BlockedHosts([]domain.BlockedRequest{b})[0].Name() + " for this task?"
	times := "once"
	if b.Count > 1 {
		times = strconv.Itoa(b.Count) + " times"
	}
	c.Body = fmt.Sprintf("The agent was refused %s %s, last at %s: %s.", b.Request(), times, hhmm(b.LastAt), b.ReasonText())
	if more := len(it.Blocked) - 1; more > 0 {
		c.Body += " " + strconv.Itoa(more) + " more on the task page."
	}
	c.Act, c.BlockedID = actBlocked, strconv.FormatInt(int64(b.ID), 10)
	if sightOf(ctx).Refusal(t.Repo) != "" {
		return
	}
	specLabel := ""
	if t.Spec != nil {
		specLabel = "Allow for " + string(t.Spec.Name)
	}
	c.Choices = []blockedChoice{{Action: "dismiss", Label: "Dismiss"}}
	for _, o := range []struct {
		action, label string
		ok            bool
	}{
		{"allow_repo", "Allow for " + t.Repo.Name(), b.AllowsForRepo()},
		{"allow_task_spec", specLabel, t.Spec != nil && b.AllowsForTaskSpec()},
		{"allow_task", "Allow for this task", b.AllowsForTask()},
	} {
		if o.ok {
			c.Choices = append(c.Choices, blockedChoice{Action: o.action, Label: o.label})
		}
	}
	c.Choices[len(c.Choices)-1].Primary = len(c.Choices) > 1
}

// capture records the answer of a handler that writes JSON, so the Inbox can word its own.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) Write(p []byte) (int, error) {
	c.body.Write(p)
	return len(p), nil
}
func (c *capture) WriteHeader(status int) { c.status = status }

var inboxDecisions = map[domain.Decision]string{
	domain.AllowedForTask: "Allowed for this task.", domain.AllowedRepo: "Allowed for the repository.",
	domain.AllowedTaskSpec: "Allowed for the saved task.", domain.Dismissed: "Dismissed.",
}

// inboxBlocked decides the first blocked request of a task through the task page's handler, so who may decide, what each
// choice writes and how it is refused stay the same.
func (s *server) inboxBlocked(w http.ResponseWriter, r *http.Request) {
	rec := &capture{header: http.Header{}, status: http.StatusOK}
	plain := r.Clone(r.Context())
	plain.Header.Del("HX-Request")
	s.decideBlocked(rec, plain)
	var got struct {
		Error    string `json:"error"`
		Decision string `json:"decision"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &got)
	if rec.status != http.StatusOK {
		inboxRefused(w, r, http.StatusConflict, cmp.Or(got.Error, "That request is not there any more."))
		return
	}
	box, names, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	var left *inboxCard
	for _, it := range box.Waiting {
		if it.Kind == domain.InboxBlocked && it.Task.ID == taskID(r) {
			c := s.cardOf(r.Context(), it, names, s.now())
			left = &c
		}
	}
	render(w, r, http.StatusOK, inboxBlockedResponse(left, cmp.Or(inboxDecisions[domain.Decision(got.Decision)], "Done."), len(box.Waiting), len(box.Done)))
}

func blockedVals(action string) string {
	b, _ := json.Marshal(map[string]string{"action": action})
	return string(b)
}
