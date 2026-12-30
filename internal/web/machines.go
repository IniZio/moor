package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// MachineService enrols machines and runs their row actions.
type MachineService interface {
	Machines(ctx context.Context) ([]domain.Machine, error)
	Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error)
	// Queue lists the queued tasks with the slots each holds, in queue order.
	Queue(ctx context.Context) ([]domain.QueuedTask, error)
	Add(ctx context.Context, by domain.Person) (domain.Enrolled, error)
	Act(ctx context.Context, id domain.RunnerID, by domain.Person, a domain.MachineAction) (domain.MachineActed, error)
}

type jsonMachine struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	State      string `json:"state"`
	Running    int    `json:"running"`
	EnrolledBy string `json:"enrolled_by"`
	// EnrolledByLogin is the forge login of an EnrolledBy that is a forge account, which EnrolledBy keeps as its key.
	EnrolledByLogin string     `json:"enrolled_by_login,omitempty"`
	Build           string     `json:"build"`
	UpdateNote      string     `json:"update_note"`
	Update          jsonUpdate `json:"update"`
	HeardAt         *time.Time `json:"heard_at"`
	Controls        bool       `json:"controls"`
	// Can is what the host's runner said it has at its last link, null for a runner that says none.
	Can *domain.HostFacts `json:"can"`
}

// jsonUpdate is where the last update the portal offered stands. State is empty when none is due.
type jsonUpdate struct {
	State  string     `json:"state"`
	Build  string     `json:"build,omitempty"`
	Reason string     `json:"reason,omitempty"`
	Since  *time.Time `json:"since,omitempty"`
}

func jsonUpdateOf(u domain.MachineUpdate) jsonUpdate {
	out := jsonUpdate{State: string(u.State), Build: u.Build, Reason: u.Reason}
	if !u.Since.IsZero() {
		out.Since = &u.Since
	}
	return out
}

func (s *server) jsonMachineOf(r *http.Request, m domain.Machine, n personNames) jsonMachine {
	out := jsonMachine{
		ID: string(m.ID), Name: m.Name, State: string(m.State(s.now())), Running: m.Unfinished(),
		EnrolledBy: string(m.EnrolledBy), EnrolledByLogin: n.login(m.EnrolledBy), Build: m.Build, UpdateNote: updateText(m.Update), Update: jsonUpdateOf(m.Update),
		Controls: m.EnrolledBy == personOf(r.Context()), Can: m.Can,
	}
	if !m.HeardAt.IsZero() {
		out.HeardAt = &m.HeardAt
	}
	return out
}

// listMachines answers a page with the rows and anything else with the machines in JSON.
func (s *server) listMachines(w http.ResponseWriter, r *http.Request) {
	ms, err := s.deps.Machines.Machines(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		w.Header().Add("Vary", "HX-Request")
		render(w, r, http.StatusOK, machinesRefreshed(machineViews(ms, personOf(r.Context()), s.enrollers(r.Context(), ms), s.now())))
		return
	}
	out := make([]jsonMachine, len(ms))
	n := s.enrollers(r.Context(), ms)
	for i, m := range ms {
		out[i] = s.jsonMachineOf(r, m, n)
	}
	w.Header().Add("Vary", "HX-Request")
	writeJSON(w, http.StatusOK, map[string]any{"hosts": out})
}

// machineRoutes are the Machines page's calls, and the runner release a host is added with.
func (s *server) machineRoutes(r chi.Router) {
	r.Get("/api/hosts", s.listMachines)
	r.Get("/api/hosts/events", s.machineEvents)
	r.Get("/api/hosts/{id}/ask", s.askMachine)
	r.Get("/api/hosts/{id}/menu", s.machineMenu)
	r.Get("/api/runner/release", s.runnerRelease)
	people := r.With(peopleOnly)
	people.Post("/api/hosts", s.addMachine)
	people.Post("/api/hosts/{id}/{action}", s.actOnMachine)
	people.Delete("/api/hosts/{id}", s.removeMachine)
}

// addMachine answers a page with the dialog that shows the join command, and anything else with the machine and
// the command in JSON. Either way it is the one place the command shows.
func (s *server) addMachine(w http.ResponseWriter, r *http.Request) {
	e, err := s.deps.Machines.Add(r.Context(), personOf(r.Context()))
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		w.Header().Set("HX-Trigger", machinesChanged)
		minutes := int(e.ExpiresAt.Sub(s.now()).Round(time.Minute).Minutes())
		render(w, r, http.StatusCreated, joinBox(string(e.Machine.ID), e.JoinCommand, minutes, s.runnerGet()))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"host": s.jsonMachineOf(r, e.Machine, s.namesOf(r.Context(), e.Machine.EnrolledBy)), "join_command": e.JoinCommand})
}

var rowActions = map[string]domain.MachineAction{"drain": domain.Drain, "resume": domain.Resume, "disconnect": domain.Disconnect, "revoke": domain.Revoke}

func (s *server) actOnMachine(w http.ResponseWriter, r *http.Request) {
	a, ok := rowActions[chi.URLParam(r, "action")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.actMachine(w, r, a)
}

func (s *server) removeMachine(w http.ResponseWriter, r *http.Request) {
	s.actMachine(w, r, domain.Remove)
}

const (
	msgNotEnroller = "Only the member who added this host can change it."
	msgNotRevoked  = "Revoke the host before you remove it."
	msgNotDraining = "This host is not draining."
)

func (s *server) actMachine(w http.ResponseWriter, r *http.Request, a domain.MachineAction) {
	acted, err := s.deps.Machines.Act(r.Context(), domain.RunnerID(chi.URLParam(r, "id")), personOf(r.Context()), a)
	switch {
	case err == nil:
		actedReply(w, r, a, acted)
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, domain.ErrNotEnroller):
		refusal(w, r, http.StatusForbidden, msgNotEnroller)
	case errors.Is(err, domain.ErrNotDraining):
		refusal(w, r, http.StatusConflict, msgNotDraining)
	case errors.Is(err, domain.ErrNotRevoked):
		refusal(w, r, http.StatusConflict, msgNotRevoked)
	default:
		serverError(w, r, err)
	}
}

// actedReply answers a page with a toast and a nudge to refresh the rows, and anything else with no content.
func actedReply(w http.ResponseWriter, r *http.Request, a domain.MachineAction, acted domain.MachineActed) {
	if !isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	w.Header().Set("HX-Trigger", machinesChanged)
	render(w, r, http.StatusOK, toastResponse(toastOK, actedText(a, acted)))
}

// refusal answers a page with a toast that leaves the page as it is, and anything else with the words.
func refusal(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if !isHTMX(r) {
		http.Error(w, msg, status)
		return
	}
	toastRefused(w, r, status, msg)
}
