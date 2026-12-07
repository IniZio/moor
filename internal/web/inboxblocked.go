package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

type blockedChoice struct {
	Action, Label string
	Primary       bool
}

const shownTasks = 3

// fillBlocked sets the card of a request refused in one or more tasks, with the choices the person may use on every one.
func fillBlocked(ctx context.Context, c *inboxCard, it domain.InboxItem, now time.Time) {
	t, b := it.Task, it.Blocked[0]
	c.Head = "Allow " + domain.BlockedHosts([]domain.BlockedRequest{b})[0].Name() + "?"
	where := plural(len(it.On()), "task")
	if t.Spec != nil {
		where += " of " + string(t.Spec.Name)
	}
	c.Body = fmt.Sprintf("Refused in %s on %s, last %s: %s", where, t.Repo.Name(), ago(now, it.At), strings.TrimSpace(string(b.Method)+" "+b.Path))
	c.Act, c.BlockedID = actBlocked, strconv.FormatInt(int64(b.ID), 10)
	if sightOf(ctx).Refusal(t.Repo) != "" {
		return
	}
	every := func(ok func(domain.BlockedRequest) bool) bool {
		return !slices.ContainsFunc(it.Blocked, func(b domain.BlockedRequest) bool { return !ok(b) })
	}
	alone := len(it.On()) == 1 && t.State.Live()
	live := slices.IndexFunc(it.On(), func(t domain.Task) bool { return t.State.Live() })
	written := live >= 0 && it.On()[live].SpecVersion > 0
	c.Choices = []blockedChoice{{Action: "dismiss", Label: "Dismiss"}}
	for _, o := range []struct {
		action, label string
		ok            bool
	}{
		{"allow_repo", "Allow for " + t.Repo.Name(), every(domain.BlockedRequest.AllowsForRepo)},
		{"allow_task_spec", "Allow for " + specName(t), t.Spec != nil && written && every(domain.BlockedRequest.AllowsForTaskSpec)},
		{"allow_task", "Allow for this task", alone && every(domain.BlockedRequest.AllowsForTask)},
	} {
		if o.ok {
			c.Choices = append(c.Choices, blockedChoice{Action: o.action, Label: o.label})
		}
	}
	c.Choices[len(c.Choices)-1].Primary = len(c.Choices) > 1
}

func (s *server) blockedSource(c *inboxCard, it domain.InboxItem, names personNames) {
	t := it.Task
	switch {
	case t.Spec != nil && strings.HasPrefix(t.Spec.File, domain.SavedSpecDir):
		c.Source, c.SourceHref = string(t.Spec.Name), savedTaskHref(t.Spec.File)
	case len(it.Tasks) > 1:
		c.Source = ""
	}
	for i, t := range it.Tasks {
		if i == shownTasks {
			c.More = len(it.Tasks) - i
			return
		}
		r := s.rowFor(domain.TaskListing{Task: t}, names)
		c.Tasks = append(c.Tasks, inboxLink{Title: "#" + string(t.ID) + " " + r.Title, Href: r.Href})
	}
}

func specName(t domain.Task) string {
	if t.Spec == nil {
		return ""
	}
	return string(t.Spec.Name)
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

// inboxBlocked decides every request of the item holding bid through the task page's choices, so the rules stay the same.
func (s *server) inboxBlocked(w http.ResponseWriter, r *http.Request) {
	bid, _ := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	box, _, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	ids := groupOf(box, domain.BlockedID(bid))
	if len(ids) == 0 || s.deps.Blocked == nil {
		inboxRefused(w, r, http.StatusConflict, "That request is not there any more.")
		return
	}
	rec := &capture{header: http.Header{}, status: http.StatusOK}
	plain := r.Clone(r.Context())
	plain.Header.Del("HX-Request")
	s.decideAll(rec, plain, ids)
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
		if it.Kind == domain.InboxBlocked && slices.ContainsFunc(it.Blocked, func(b domain.BlockedRequest) bool { return slices.Contains(ids, b.ID) }) {
			c := s.cardOf(r.Context(), it, names, s.now())
			left = &c
		}
	}
	render(w, r, http.StatusOK, inboxBlockedResponse(left, cmp.Or(inboxDecisions[domain.Decision(got.Decision)], "Done."), len(box.Waiting), len(box.Done)))
}

func groupOf(box domain.Inbox, id domain.BlockedID) []domain.BlockedID {
	for _, it := range box.Waiting {
		if slices.ContainsFunc(it.Blocked, func(b domain.BlockedRequest) bool { return b.ID == id }) {
			ids := make([]domain.BlockedID, len(it.Blocked))
			for i, b := range it.Blocked {
				ids[i] = b.ID
			}
			return ids
		}
	}
	return nil
}

func blockedVals(action string) string {
	b, _ := json.Marshal(map[string]string{"action": action})
	return string(b)
}
