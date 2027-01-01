package web

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// refusedHeading names the Box page's section of refused requests, which the proxy's refusal text points at.
const refusedHeading = "Refused requests"

// boxRefusedDecided is the event a decision from the page's rows raises, so the page draws itself again in place and
// an open shell stays open.
const boxRefusedDecided = "box-refused-decided"

// boxRefusedRow is one host the Box's proxy refused that nobody decided: ID is its newest request, Request that request,
// Seen how often and when it was last refused.
type boxRefusedRow struct {
	ID, Name, Request, More, Seen string
}

// boxRefused is the refused hosts of the held Box of v for its maker alone, as its Inbox card lists them: the ones a
// line of the Box may allow and no organisation rule covers. Whoever else reads the page sees none.
func (s *server) boxRefused(ctx context.Context, v boxPageView) []boxRefusedRow {
	if !v.Row.Mine || v.Row.ID == 0 || s.deps.BoxSpecs == nil {
		return nil
	}
	list, err := s.deps.BoxSpecs.BoxBlocked(ctx, personOf(ctx), v.Row.Ref())
	if err != nil {
		slog.WarnContext(ctx, "read the refused requests of the Box", "box", v.Row.Ref(), "err", err)
		return nil
	}
	org := s.orgRules(ctx)
	open := slices.DeleteFunc(list, func(b domain.BlockedRequest) bool {
		return b.Decision != domain.Undecided || !b.AllowsForBox() || org.of(b.Host, b.Port) != ""
	})
	var rows []boxRefusedRow
	for _, h := range (domain.InboxItem{Blocked: open}).Hosts() {
		row := blockedHostRow(h, domain.Task{}, nil)
		n := 0
		for _, e := range h.Entries {
			n += e.Count
		}
		rows = append(rows, boxRefusedRow{ID: row.ID, Name: row.Name, Request: row.Request, More: row.More, Seen: plural(n, "time") + " · last " + hhmm(h.LastAt)})
	}
	return rows
}

// errorOf is the error a handler that writes JSON answered.
func errorOf(body []byte) string {
	var got struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &got)
	return got.Error
}

// boxRefusedDecide serves POST /boxes/{ref}/blocked/{bid} from the page's rows: Allow, or Dismiss, of the requests of bid's
// host, through the same decisions the Inbox and the API make, then the page again: drawn in place from htmx.
func (s *server) boxRefusedDecide(w http.ResponseWriter, r *http.Request) {
	ref, by := chi.URLParam(r, "ref"), personOf(r.Context())
	list, err := s.deps.BoxSpecs.BoxBlocked(r.Context(), by, ref)
	if s.boxSpecRefused(w, r, ref, err) {
		return
	}
	bid, _ := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	at := slices.IndexFunc(list, func(b domain.BlockedRequest) bool { return int64(b.ID) == bid })
	if at < 0 || s.deps.Blocked == nil {
		http.NotFound(w, r)
		return
	}
	action := r.FormValue("action")
	if action != "allow_box" && action != "dismiss" {
		refuse(w, r, http.StatusBadRequest, "The action is allow_box or dismiss.")
		return
	}
	_, ids := pick(list, list[at], false, func(b domain.BlockedRequest) bool { return action == "dismiss" || b.AllowsForBox() })
	rec := &capture{header: http.Header{}, status: http.StatusOK}
	plain := r.Clone(r.Context())
	plain.Header.Del("HX-Request")
	s.decideAll(rec, plain, ids)
	if rec.status != http.StatusOK {
		refuse(w, r, rec.status, cmp.Or(errorOf(rec.body.Bytes()), "That request is not there any more."))
		return
	}
	if isHTMX(r) {
		w.Header().Set("HX-Trigger", boxRefusedDecided)
		return
	}
	http.Redirect(w, r, "/boxes/"+url.PathEscape(strings.TrimSpace(ref)), http.StatusSeeOther)
}
