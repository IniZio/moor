package web

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// markAllVals is what Mark all done posts: the ended tasks the page listed, so one that ends after the page was drawn is
// not marked by a click on a list that never showed it.
func markAllVals(ids []domain.TaskID) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return jsonVals("tasks", strings.Join(parts, ","))
}

func jsonVals(key, val string) string {
	b, _ := json.Marshal(map[string]string{key: val})
	return string(b)
}

// inboxDoneAll keeps what Undo needs in the toast's button, so nothing is stored for it.
func (s *server) inboxDoneAll(w http.ResponseWriter, r *http.Request) {
	if s.deps.Notify == nil {
		s.notFound(w, r)
		return
	}
	box, _, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	listed := strings.Split(r.PostFormValue("tasks"), ",")
	ids := slices.DeleteFunc(box.Notices(), func(id domain.TaskID) bool { return !slices.Contains(listed, string(id)) })
	var was map[domain.TaskID]time.Time
	if len(ids) > 0 {
		if was, err = s.deps.Notify.MarkAllSeen(r.Context(), personOf(r.Context()), ids); err != nil {
			serverError(w, r, err)
			return
		}
	}
	msg, undo := "Nothing to mark done.", undoAction{}
	if len(was) > 0 {
		msg, undo = fmt.Sprintf("Marked %d done.", len(was)), markedVals(was)
	}
	s.inboxMarked(w, r, msg, undo)
}

func markedVals(was map[domain.TaskID]time.Time) undoAction {
	ids := slices.Sorted(maps.Keys(was))
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
		if at := was[id]; !at.IsZero() {
			parts[i] += "@" + strconv.FormatInt(at.UnixMicro(), 10)
		}
	}
	return undoDone(jsonVals("marked", strings.Join(parts, ",")))
}

func (s *server) inboxUndoDone(w http.ResponseWriter, r *http.Request) {
	if s.deps.Notify == nil {
		s.notFound(w, r)
		return
	}
	box, _, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	ended := map[domain.TaskID]bool{}
	for _, it := range box.Done {
		ended[it.Task.ID] = ended[it.Task.ID] || it.Ended()
	}
	was := parseMarked(r.PostFormValue("marked"), ended, s.now())
	msg := "Nothing to put back."
	if len(was) > 0 {
		if err := s.deps.Notify.RestoreSeen(r.Context(), personOf(r.Context()), was); err != nil {
			serverError(w, r, err)
			return
		}
		msg = fmt.Sprintf("Put back %d in Waiting.", len(was))
	}
	s.inboxMarked(w, r, msg, undoAction{})
}

// inboxMarked answers with the list as it is now, so the cards that left go and the ones that need an answer stay.
func (s *server) inboxMarked(w http.ResponseWriter, r *http.Request, msg string, undo undoAction) {
	box, names, err := s.inbox(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	if asks := len(box.Waiting) - len(box.Notices()); undo.URL != "" && asks > 0 {
		msg += " " + stillNeed(asks)
	}
	v := inboxView{List: "waiting", Waiting: len(box.Waiting), Done: len(box.Done), Cards: s.cardsOf(r.Context(), box, names), MarkAll: markAllVals(box.Notices())}
	v.Sel = s.detailOf(r.Context(), v.Cards, 0, names)
	render(w, r, http.StatusOK, inboxMarkedResponse(msg, undo, v))
}

func stillNeed(n int) string {
	if n == 1 {
		return "1 still needs an answer."
	}
	return fmt.Sprintf("%d still need an answer.", n)
}

func parseMarked(field string, ended map[domain.TaskID]bool, now time.Time) map[domain.TaskID]time.Time {
	was := map[domain.TaskID]time.Time{}
	for _, f := range strings.Split(field, ",") {
		id, micro, hadSeen := strings.Cut(f, "@")
		if !ended[domain.TaskID(id)] {
			continue
		}
		if !hadSeen {
			was[domain.TaskID(id)] = time.Time{}
			continue
		}
		if at, err := strconv.ParseInt(micro, 10, 64); err == nil && at > 0 && !time.UnixMicro(at).After(now) {
			was[domain.TaskID(id)] = time.UnixMicro(at)
		}
	}
	return was
}
