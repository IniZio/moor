package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Approvals is a command line's sign-in that a signed-in person approves on the portal's own page. A SignIn with no
// device flow of its own may offer it.
type Approvals interface {
	ApprovalStart(ctx context.Context, name string, purpose domain.ApprovalFor) (domain.Device, error)
	ApprovalFinish(ctx context.Context, deviceCode string, purpose domain.ApprovalFor) (d domain.DeviceSignIn, session string, err error)
	ApprovalAsk(ctx context.Context, userCode string) (domain.DeviceSignIn, error)
	ApprovalDecide(ctx context.Context, userCode string, by domain.Person, approve bool) (domain.ApprovalFor, error)
}

const (
	devicePagePath = "/signin/device"
	maxDeviceName  = 60
	noteTypeCode   = "Type the code your terminal shows."
	noteCodeGone   = "That code is unknown or past its time, so type the code your terminal shows now."
	msgApproved    = "A command's own sign-in cannot approve another. Open this address in a browser where you signed in."
)

type approvedKey struct{}

// providerSignedOnly refuses a session an approval handed out: approving with it would renew it past its life for good.
func providerSignedOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if approved, _ := r.Context().Value(approvedKey{}).(bool); approved {
			refusal(w, r, http.StatusForbidden, msgApproved)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) approvalRoutes(r chi.Router, guard func(http.Handler) http.Handler, a Approvals) {
	r.Post(devicePagePath, func(w http.ResponseWriter, r *http.Request) { approvalStart(w, r, a) })
	r.Post(devicePagePath+"/token", func(w http.ResponseWriter, r *http.Request) { s.approvalToken(w, r, a) })
	people := r.With(guard, s.person, peopleOnly, providerSignedOnly)
	people.Get(devicePagePath, func(w http.ResponseWriter, r *http.Request) { s.approvalPage(w, r, a) })
	people.Post(devicePagePath+"/approve", func(w http.ResponseWriter, r *http.Request) { s.approvalDecide(w, r, a, true) })
	people.Post(devicePagePath+"/refuse", func(w http.ResponseWriter, r *http.Request) { s.approvalDecide(w, r, a, false) })
}

func approvalStart(w http.ResponseWriter, r *http.Request, a Approvals) {
	var in struct {
		Name string             `json:"name"`
		For  domain.ApprovalFor `json:"for"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Send the name as JSON."})
			return
		}
	}
	name := strings.TrimSpace(in.Name)
	if utf8.RuneCountInString(name) > maxDeviceName || strings.ContainsFunc(name, func(c rune) bool { return !unicode.IsPrint(c) }) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The name is at most 60 printable characters."})
		return
	}
	if in.For != domain.ApprovalSignIn && in.For != domain.ApprovalHost {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Send for as host, or leave it out for a sign-in."})
		return
	}
	d, err := a.ApprovalStart(r.Context(), name, in.For)
	writeDevice(w, r, d, err)
}

func (s *server) approvalPage(w http.ResponseWriter, r *http.Request, a Approvals) {
	code := r.URL.Query().Get("code")
	if code == "" {
		s.renderApproval(w, r, http.StatusOK, deviceView{Note: noteTypeCode})
		return
	}
	d, err := a.ApprovalAsk(r.Context(), code)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.renderApproval(w, r, http.StatusNotFound, deviceView{Note: noteCodeGone})
	case err != nil:
		serverError(w, r, err)
	default:
		s.renderApproval(w, r, http.StatusOK, deviceView{
			Who: shownName(r.Context()), Code: d.ShownCode(), Name: d.Name, Started: d.Started.UTC().Format("15:04 UTC, 2 Jan"), Host: d.For == domain.ApprovalHost,
		})
	}
}

func (s *server) approvalDecide(w http.ResponseWriter, r *http.Request, a Approvals, approve bool) {
	purpose, err := a.ApprovalDecide(r.Context(), r.PostFormValue("code"), personOf(r.Context()), approve)
	what, verb := "Sign-in", map[bool]string{true: "approved", false: "refused"}[approve]
	if purpose == domain.ApprovalHost {
		what = "Host"
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.renderApproval(w, r, http.StatusNotFound, deviceView{Note: noteCodeGone})
	case err != nil:
		serverError(w, r, err)
	default:
		s.renderApproval(w, r, http.StatusOK, deviceView{Done: what + " " + verb, Host: purpose == domain.ApprovalHost})
	}
}

type deviceView struct {
	Note, Done               string
	Who, Code, Name, Started string
	Host                     bool
}

func (s *server) renderApproval(w http.ResponseWriter, r *http.Request, status int, v deviceView) {
	render(w, r, status, deviceApprovePage(page{Org: s.cfg.OrgName, Build: s.cfg.Build}, v))
}
