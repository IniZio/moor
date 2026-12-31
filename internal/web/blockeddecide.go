package web

import (
	"context"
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
