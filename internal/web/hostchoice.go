package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

const anyHost = "Any host"

// hostChoices are the joined hosts a person may ask for, the default first, and none when there are not two to choose between.
func hostChoices(ms []domain.Machine) []formChoice {
	first, out := formChoice{Label: anyHost}, []formChoice{{}}
	for _, m := range ms {
		if !m.Joined() {
			continue
		}
		if m.Default {
			first.Label = "Default (" + m.Name + ")"
		}
		out = append(out, formChoice{Value: string(m.ID), Label: m.Name})
	}
	if len(out) < 3 {
		return nil
	}
	out[0] = first
	return out
}

func (s *server) hostChoices(ctx context.Context) []formChoice {
	if s.deps.Machines == nil {
		return nil
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return nil
	}
	return hostChoices(ms)
}

// askedHost is the host ref names by name or id, empty for none, or a *startRefusal when no work may ask for it.
func (s *server) askedHost(ctx context.Context, ref string) (domain.RunnerID, error) {
	if ref = strings.TrimSpace(ref); ref == "" {
		return "", nil
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return "", fmt.Errorf("list hosts: %w", err)
	}
	m, err := domain.HostNamed(ms, ref)
	if err != nil {
		return "", refusedStart(err.Error())
	}
	return m.ID, nil
}

// startPlace is the Box and the host a start asks for. A task in a Box runs on the Box's host, so it may ask for no other.
func (s *server) startPlace(ctx context.Context, in startBody) (domain.Box, domain.RunnerID, error) {
	box, err := s.startBox(ctx, in)
	if err != nil {
		return domain.Box{}, "", err
	}
	host, err := s.askedHost(ctx, in.Host)
	switch {
	case err != nil || box.Key == "":
		return box, host, err
	case host != "" && host != box.Host:
		on := cmp.Or(s.hostNames(ctx)[box.Host], string(box.Host))
		return domain.Box{}, "", refusedStart(fmt.Sprintf("Box %s is on %s, and its tasks run there.", box.Name, on))
	}
	return box, "", nil
}

func defaultChoices(ms []domain.Machine) []formChoice {
	out := []formChoice{{Label: anyHost, On: true}}
	for _, m := range ms {
		if m.Joined() {
			out = append(out, formChoice{Value: string(m.ID), Label: m.Name, On: m.Default})
			out[0].On = out[0].On && !m.Default
		}
	}
	return out
}

func readDefaultHost(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := r.ParseForm(); err != nil {
			return "", fmt.Errorf("read the form: %w", err)
		}
		if !r.PostForm.Has("host") {
			return "", errors.New("no host field")
		}
		return r.PostForm.Get("host"), nil
	}
	var body struct {
		Host *string `json:"host"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return "", fmt.Errorf("read the body: %w", err)
	}
	if body.Host == nil {
		return "", errors.New("no host field")
	}
	return *body.Host, nil
}

// setDefaultHost serves PUT /api/hosts/default: the host work that names none goes to, or none for an empty one.
func (s *server) setDefaultHost(w http.ResponseWriter, r *http.Request) {
	ref, err := readDefaultHost(w, r)
	if err != nil {
		refusal(w, r, http.StatusBadRequest, "Send the host as {\"host\": \"build-1\"}, or an empty one for no default.")
		return
	}
	host, err := s.askedHost(r.Context(), ref)
	var refused *startRefusal
	if errors.As(err, &refused) {
		refusal(w, r, refused.status, refused.why)
		return
	}
	if err == nil {
		err = s.deps.Machines.SetDefault(r.Context(), host)
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	case !isHTMX(r):
		w.WriteHeader(http.StatusNoContent)
	default:
		text := "No default host. Any host takes work."
		if host != "" {
			text = s.hostNames(r.Context())[host] + " is the default host."
		}
		w.Header().Set("HX-Reswap", "none")
		w.Header().Set("HX-Trigger", machinesChanged)
		render(w, r, http.StatusOK, toastResponse(toastOK, text))
	}
}

// onlyView words the wait of a task that may start on one host alone, and is nil for a kind the general words fit.
func onlyView(w domain.Wait, ms []domain.Machine) *waitView {
	if w.Kind == domain.WaitOtherMachine && w.Why == domain.HostPrepared {
		return nil
	}
	i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == w.Only })
	if i < 0 || !ms[i].RevokedAt.IsZero() {
		return waitOf(w.Kind, "Queued for a host that was removed.", "", "Stop this task and start it on another host.")
	}
	name := displayName(ms[i])
	on := name + ", " + string(w.Why)
	if w.Kind == domain.WaitSlotsTaken {
		return takenView(w, name, on)
	}
	slots := 0
	if ms[i].Room != nil {
		slots = ms[i].Room.Slots
	}
	head := map[domain.WaitKind]string{
		domain.WaitOtherMachine: name + " is not linked.",
		domain.WaitReconnecting: reconnectingText(w, ms),
		domain.WaitDraining:     name + " is draining and takes no new tasks.",
		domain.WaitMachineSmall: fmt.Sprintf("%s has %d of the %d slots this task holds.", name, slots, w.Slots),
	}[w.Kind]
	if head == "" {
		return nil
	}
	return waitOf(w.Kind, "Queued for "+on+".", head, "")
}

func takenView(w domain.Wait, name, on string) *waitView {
	v := waitOf(w.Kind, "Queued for a free slot on "+on+".", name+"'s slots are taken", "")
	if len(w.Holders)+len(w.Boxes) == 0 {
		return waitOf(w.Kind, v.Waits, v.Head+".", "")
	}
	v.Head, v.Text = v.Head+" by", v.Text+" by"
	for _, id := range w.Holders {
		v.Tasks = append(v.Tasks, string(id))
	}
	return v.naming(w, personNames{})
}
