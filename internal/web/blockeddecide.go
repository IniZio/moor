package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// quietAction is a choice of the Don't notify group, or Notify again: the decision it leaves and the toast that says so.
type quietAction struct {
	decision domain.Decision
	msg      string
	press    func(BlockedRequests, context.Context, []domain.BlockedID, domain.Person) error
}

var quietActions = map[string]quietAction{
	"dismiss":      {domain.Dismissed, "Dismissed.", BlockedRequests.Dismiss},
	"dismiss_repo": {domain.DismissedRepo, "Dismissed for the repository.", BlockedRequests.DismissForRepo},
	"notify_again": {domain.Undecided, "It shows in the Inbox again the next time it is refused.", BlockedRequests.NotifyAgain},
}

// decided answers a decision: JSON to a client, and to the task page the row drawn again as it now is, with a toast.
func (s *server) decided(w http.ResponseWriter, r *http.Request, msg string, body any) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, body)
		return
	}
	row, ok := s.rowNow(r)
	if !ok {
		answer(w, r, msg, body)
		return
	}
	render(w, r, http.StatusOK, decidedRow(runView{Row: rowView{ID: string(taskID(r))}}, row, msg))
}

// rowNow is the row of the request the URL names, read again after a decision on it.
func (s *server) rowNow(r *http.Request) (blockedRowView, bool) {
	t, err := s.deps.Tasks.Load(r.Context(), taskID(r))
	if err != nil {
		return blockedRowView{}, false
	}
	bid, _ := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	for _, b := range s.blockedList(r.Context(), t.ID) {
		if int64(b.ID) == bid {
			row, _ := blockedRowOf(b, t, s.orgRules(r.Context()), s.makesBox(r.Context(), t))
			return row, true
		}
	}
	return blockedRowView{}, false
}

// allowTaskSpec saves the request's line to the spec the task runs from. Its toast names the version.
func (s *server) allowTaskSpec(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID, by domain.Person) {
	got, err := s.deps.Blocked.AllowTaskSpec(r.Context(), ids, by)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale), errors.Is(err, domain.ErrStaleSettings):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The saved task changed while saving. Choose Allow again."})
		return
	case errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	case err != nil:
		blockedError(w, r, err)
		return
	}
	msg := fmt.Sprintf("Added %s to %s as v%d. This task uses it from now on.", got.Line.Host, got.File, got.Version)
	s.decided(w, r, msg, map[string]any{"decision": string(domain.AllowedTaskSpec), "file": got.File, "version": got.Version})
}

// allowBox saves the request's line to the lines of the Box it was refused in. Its toast names the version.
func (s *server) allowBox(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID, by domain.Person) {
	got, err := s.deps.Blocked.AllowBox(r.Context(), ids, by)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale), errors.Is(err, domain.ErrStaleSettings):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This Box's lines changed while saving. Choose Allow again."})
		return
	case errors.Is(err, domain.ErrNotBoxOwner):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only the person who made this Box allows for it."})
		return
	case errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	case err != nil:
		blockedError(w, r, err)
		return
	}
	msg := fmt.Sprintf("Added %s to the lines of this Box as v%d. Allowed for this Box. It lasts until the Box is deleted.", got.Line.Host, got.Version)
	s.decided(w, r, msg, map[string]any{"decision": string(domain.AllowedBox), "host": got.Line.Host.String(), "box": got.Box, "version": got.Version})
}
