package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// BoxSpecKeeper keeps a held Box's own lines, ref being its id or a name by holds. Only its maker reads or saves them.
type BoxSpecKeeper interface {
	BoxSpec(ctx context.Context, by domain.Person, ref string) (domain.SettingsVersion, error)
	SaveBoxSpec(ctx context.Context, by domain.Person, ref string, base int, text string) (domain.SettingsVersion, error)
	// BoxBlocked lists the requests the Box's proxy refused while no task worked in it.
	BoxBlocked(ctx context.Context, by domain.Person, ref string) ([]domain.BlockedRequest, error)
}

// BoxLinesReader reads the hosts a Box's own lines let it reach. Unlike BoxSpecKeeper it asks no maker: the hosts carry no
// credential, and the Box page shows them to whoever sees the page.
type BoxLinesReader interface {
	BoxHosts(ctx context.Context, key domain.TaskID) ([]domain.HostAllow, error)
}

// boxBlocked serves GET /api/boxes/{ref}/blocked to the Box's maker.
func (s *server) boxBlocked(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	list, err := s.deps.BoxSpecs.BoxBlocked(r.Context(), personOf(r.Context()), ref)
	if !s.boxSpecRefused(w, r, ref, err) {
		writeJSON(w, http.StatusOK, map[string]any{"blocked_requests": jsonBlockedOf(list)})
	}
}

// allowOnBox serves POST /api/boxes/{ref}/blocked/{bid} with allow_box, the one Allow a refusal with no task takes.
func (s *server) allowOnBox(w http.ResponseWriter, r *http.Request) {
	ref, by := chi.URLParam(r, "ref"), personOf(r.Context())
	list, err := s.deps.BoxSpecs.BoxBlocked(r.Context(), by, ref)
	if s.boxSpecRefused(w, r, ref, err) {
		return
	}
	bid, err := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	if err != nil || s.deps.Blocked == nil || !slices.ContainsFunc(list, func(b domain.BlockedRequest) bool { return int64(b.ID) == bid }) {
		http.NotFound(w, r)
		return
	}
	if actionOf(w, r) != "allow_box" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The action is allow_box."})
		return
	}
	s.allowBox(w, r, []domain.BlockedID{domain.BlockedID(bid)}, by)
}

func (s *server) boxSpec(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	v, err := s.deps.BoxSpecs.BoxSpec(r.Context(), personOf(r.Context()), ref)
	if !s.boxSpecRefused(w, r, ref, err) {
		writeJSON(w, http.StatusOK, map[string]any{"text": v.Text, "version": v.N})
	}
}

// saveBoxSpec saves {base, text} as the Box's next lines and answers the new version, a refused line and a stale base
// as a saved task's save answers them.
func (s *server) saveBoxSpec(w http.ResponseWriter, r *http.Request) {
	ref, ctx := chi.URLParam(r, "ref"), r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Base int    `json:"base"`
		Text string `json:"text"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || in.Base < 0 {
		refuse(w, r, http.StatusBadRequest, "Send the Box's lines as {\"base\": the version you read, \"text\": \"permissions: ...\"}.")
		return
	}
	v, err := s.deps.BoxSpecs.SaveBoxSpec(ctx, personOf(ctx), ref, in.Base, in.Text)
	var invalid *domain.InvalidSettingsError
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case errors.As(err, &stale):
		cur, err := s.deps.BoxSpecs.BoxSpec(ctx, personOf(ctx), ref)
		if !s.boxSpecRefused(w, r, ref, err) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "Not saved. Someone saved v" + strconv.Itoa(cur.N) + " while you were editing.", "newest": cur.N, "version": cur.N, "text": cur.Text,
			})
		}
	case !s.boxSpecRefused(w, r, ref, err):
		writeJSON(w, http.StatusOK, map[string]any{"version": v.N})
	}
}

func (s *server) boxSpecRefused(w http.ResponseWriter, r *http.Request, ref string, err error) bool {
	code, why := boxRefusal(err, ref)
	switch {
	case code != 0:
		refuse(w, r, code, why)
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		return false
	}
	return true
}
