package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// peerTypeWait bounds a line typed through the replica that holds the task's link.
const peerTypeWait = 30 * time.Second

// seatHeld refuses a line while another person holds the steering seat, which may be mid-line: a pasted line would
// join theirs.
type seatHeld string

func (h seatHeld) Error() string { return string(h) + " has the keyboard." }

// typeAs types text into the session on this replica as by, the way a person at the message box does.
func (s *server) typeAs(ctx context.Context, id domain.TaskID, by domain.Person, text string) (task.Outcome, bool, error) {
	if h, name := s.seats.holder(id); h != "" && h != by {
		return task.Outcome{}, false, seatHeld(name)
	}
	out, err := s.deps.Act.Steer(ctx, id)
	if err != nil {
		return out, false, fmt.Errorf("steer %s: %w", id, err)
	}
	held, err := s.deps.Terms.Type(ctx, id, text)
	if err != nil {
		return out, false, fmt.Errorf("type to %s: %w", id, err)
	}
	return out, held, nil
}

// deliver types an answered ask's answer into its agent's terminal as by, and keeps whether that worked. A failure is
// kept on the ask for a person to see and send again; nothing retries it.
func (s *server) deliver(ctx context.Context, a domain.Ask, by domain.Person) (domain.Ask, error) {
	d, why := domain.AnswerDelivered, s.typeAnswer(ctx, a.Task, by, a.AnswerLine())
	if why != "" {
		d = domain.AnswerUndelivered
	}
	got, err := s.deps.Asks.Deliver(ctx, a.Task, a.ID, d, why)
	if err != nil {
		return a, fmt.Errorf("keep the delivery of ask %d: %w", a.ID, err)
	}
	return got, nil
}

// typeAnswer types line here or through the replica that holds the link, and says why it failed, empty when it did not.
func (s *server) typeAnswer(ctx context.Context, id domain.TaskID, by domain.Person, line string) string {
	holder, here, err := s.deps.Terms.TermHolder(ctx, id)
	if err == nil && !here {
		return s.typeAt(ctx, holder, id, by, line)
	}
	if err == nil {
		_, _, err = s.typeAs(ctx, id, by, line)
	}
	var seat seatHeld
	switch {
	case err == nil:
		return ""
	case errors.As(err, &seat):
		return seat.Error()
	}
	if _, msg := s.termProblem(ctx, id, err); msg != "" {
		return msg
	}
	return err.Error()
}

// typeAt posts line to the input hop target of the replica that holds the link, as by.
func (s *server) typeAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, line string) string {
	u, err := url.Parse(holder)
	if s.cfg.InternalSecret == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errNoPeer.Error()
	}
	body, _ := json.Marshal(map[string]string{"text": line})
	target := url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/internal/terminal/" + string(id) + "/input"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.InternalSecret)
	req.Header.Set(peerPerson, string(by))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: peerTypeWait}).Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errNoPeer, err).Error()
	}
	defer func() { _ = resp.Body.Close() }()
	var refused struct {
		Error string `json:"error"`
	}
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return ""
	case resp.Header.Get(relinkHeader) != "":
		return runnerReconnecting
	case json.NewDecoder(io.LimitReader(resp.Body, maxTyped)).Decode(&refused) == nil && refused.Error != "":
		return refused.Error
	}
	return "the replica that holds the terminal answered " + resp.Status
}

// redeliverAsk is a person sending an answer again whose typing failed.
func (s *server) redeliverAsk(w http.ResponseWriter, r *http.Request) {
	ask, err := strconv.ParseInt(chi.URLParam(r, "ask"), 10, 64)
	if err != nil {
		http.Error(w, "no such ask", http.StatusNotFound)
		return
	}
	list, err := s.deps.Asks.List(r.Context(), taskID(r))
	if err != nil {
		serverError(w, r, err)
		return
	}
	for _, a := range list {
		if a.ID != ask {
			continue
		}
		if !a.Answered || (a.Delivery != domain.AnswerUndelivered && a.Delivery != domain.AnswerDue) {
			http.Error(w, "only an answer that did not reach the agent is sent again", http.StatusConflict)
			return
		}
		got, err := s.deliver(r.Context(), a, personOf(r.Context()))
		s.writeAsk(w, r, got, err)
		return
	}
	http.Error(w, "no such ask", http.StatusNotFound)
}
