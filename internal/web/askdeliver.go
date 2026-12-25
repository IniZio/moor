package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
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

// keyboardHeader names who holds the keyboard on a line refused for it; a replica older than the answer queue sends none.
const keyboardHeader = "X-Moor-Keyboard"

// heldHeader marks a typed line the runner held for an agent not ready for input.
const heldHeader = "X-Moor-Held"

// QueuedBehind says an answer waits for name to let go of the keyboard.
func QueuedBehind(name string) string {
	return "Reply saved. It is typed when " + name + " lets go of the keyboard."
}

type typeRefusal string

func (r typeRefusal) Error() string { return string(r) }

// typeAs types text into the session on this replica as by, the way a person at the message box does. It says what the
// line waits for when the runner held it, empty when it went in; line names a person's line, which the runner notes by
// it once it went in.
func (s *server) typeAs(ctx context.Context, id domain.TaskID, by domain.Person, text, line string) (task.Outcome, string, error) {
	if h, name := s.seats.holder(id); h != "" && h != by {
		return task.Outcome{}, "", seatHeld(name)
	}
	out, err := s.deps.Act.Steer(ctx, id)
	if err != nil {
		return out, "", fmt.Errorf("steer %s: %w", id, err)
	}
	waits, err := s.deps.Terms.Type(ctx, id, text, line)
	if err != nil {
		return out, "", fmt.Errorf("type to %s: %w", id, err)
	}
	return out, waits, nil
}

// typeLine is typeAs for a line a person typed, which it keeps as a message of the task's conversation once the runner
// took it or held it, held with what it waits for. A line that failed to save is logged: it reached the agent all the
// same.
func (s *server) typeLine(ctx context.Context, id domain.TaskID, by domain.Person, text string) (task.Outcome, bool, error) {
	line := newLineID()
	out, waits, err := s.typeAs(ctx, id, by, text, line)
	if err != nil || s.deps.Messages == nil {
		return out, waits != "", err
	}
	d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped}
	if waits != "" {
		d.ID, d.Held = line, waits
	}
	if _, rerr := s.deps.Messages.RecordMessage(context.WithoutCancel(ctx), id, d); rerr != nil {
		slog.WarnContext(ctx, "keep a typed line", "task", id, "err", rerr)
	}
	return out, waits != "", nil
}

// newLineID names a line a person typed, so the runner can say when a line it held went in.
func newLineID() string {
	return "line-" + rand.Text()
}

// deliver claims an answered ask's answer, so one caller types it, types it as by, and keeps how that went: due while
// another person holds the keyboard, who types it on letting go, or failed for a person to send again. An answer to a
// task that gave up its slot stays due: its machine types it once the task has a slot again.
func (s *server) deliver(ctx context.Context, a domain.Ask, by domain.Person) (domain.Ask, error) {
	t, err := s.deps.Tasks.Load(ctx, a.Task)
	if err != nil {
		return a, fmt.Errorf("deliver to task %s: %w", a.Task, err)
	}
	if t.GaveUpSlot() {
		return s.deliverWithSlot(ctx, a)
	}
	claimed, err := s.deps.Asks.Claim(ctx, a.Task, a.ID)
	if err != nil {
		return a, fmt.Errorf("claim ask %d: %w", a.ID, err)
	}
	_, err = s.typeAnswer(ctx, a.Task, by, a.AnswerLine(), false)
	if err == nil {
		return claimed, nil
	}
	d, why := domain.AnswerUndelivered, err.Error()
	if seat := seatHeld(""); errors.As(err, &seat) {
		d, why = domain.AnswerDue, QueuedBehind(string(seat))
	}
	got, err := s.deps.Asks.Deliver(ctx, a.Task, a.ID, d, why)
	if err != nil {
		return a, fmt.Errorf("keep the delivery of ask %d: %w", a.ID, err)
	}
	return got, nil
}

// deliverWithSlot leaves a's answer due for the machine to type, one whose typing failed too, and asks for the slot.
func (s *server) deliverWithSlot(ctx context.Context, a domain.Ask) (domain.Ask, error) {
	if a.Delivery == domain.AnswerUndelivered {
		var err error
		if a, err = s.deps.Asks.Deliver(ctx, a.Task, a.ID, domain.AnswerDue, ""); err != nil {
			return a, fmt.Errorf("keep ask %d due: %w", a.ID, err)
		}
	}
	if _, err := s.deps.Act.WantSlot(ctx, a.Task); err != nil {
		return a, fmt.Errorf("the slot of %s: %w", a.Task, err)
	}
	return a, nil
}

// typeDue types the task's answers still due, in the order they were given, as by. An answer another caller claimed
// first is theirs to type.
func (s *server) typeDue(ctx context.Context, id domain.TaskID, by domain.Person) error {
	list, err := s.deps.Asks.List(ctx, id)
	if err != nil {
		return fmt.Errorf("asks of %s: %w", id, err)
	}
	list = slices.DeleteFunc(list, func(a domain.Ask) bool { return !a.Answered || a.Delivery != domain.AnswerDue })
	slices.SortStableFunc(list, func(a, b domain.Ask) int { return a.AnsweredAt.Compare(b.AnsweredAt) })
	for _, a := range list {
		if _, err := s.deliver(ctx, a, by); err != nil && !errors.Is(err, domain.ErrRefused) {
			return err
		}
	}
	return nil
}

// letGo frees v's seat, and types the answers due on the task once that freed the keyboard.
func (s *server) letGo(ctx context.Context, id domain.TaskID, v *viewer) {
	if !s.seats.leave(id, v) || s.deps.Asks == nil {
		return
	}
	if err := s.typeDue(context.WithoutCancel(ctx), id, ""); err != nil {
		slog.WarnContext(ctx, "type the answers due", "task", id, "err", err)
	}
}

// typeAnswer types line here or through the replica that holds the link, and says whether the runner held it for an
// agent not ready for input; its error reads as why it failed.
func (s *server) typeAnswer(ctx context.Context, id domain.TaskID, by domain.Person, line string, typed bool) (bool, error) {
	holder, here, err := s.deps.Terms.TermHolder(ctx, id)
	if err == nil && !here {
		return s.typeAt(ctx, holder, id, by, line)
	}
	held := false
	if err == nil {
		if typed {
			_, held, err = s.typeLine(ctx, id, by, line)
		} else {
			var waits string
			_, waits, err = s.typeAs(ctx, id, by, line, "")
			held = waits != ""
		}
	}
	var seat seatHeld
	if err == nil || errors.As(err, &seat) {
		return held, err
	}
	if _, msg := s.termProblem(ctx, id, err); msg != "" {
		return false, typeRefusal(msg)
	}
	return false, err
}

// typeAt posts line to the input hop target of the replica that holds the link, as by, and says whether the runner
// held it.
func (s *server) typeAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, line string) (bool, error) {
	u, err := url.Parse(holder)
	if s.cfg.InternalSecret == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false, errNoPeer
	}
	body, _ := json.Marshal(map[string]string{"text": line})
	target := url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/internal/terminal/" + string(id) + "/input"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("type to %s: %w", id, err)
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.InternalSecret)
	req.Header.Set(peerPerson, string(by))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: peerTypeWait}).Do(req)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errNoPeer, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.Header.Get(heldHeader) != "", typedRefusal(resp)
}

// typedRefusal reads why the replica that holds the link did not type a line, nil when it did.
func typedRefusal(resp *http.Response) error {
	var refused struct {
		Error string `json:"error"`
	}
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.Header.Get(keyboardHeader) != "":
		return seatHeld(resp.Header.Get(keyboardHeader))
	case resp.Header.Get(relinkHeader) != "":
		return typeRefusal(runnerReconnecting)
	case json.NewDecoder(io.LimitReader(resp.Body, maxTyped)).Decode(&refused) == nil && refused.Error != "":
		return typeRefusal(refused.Error)
	}
	return typeRefusal("the replica that holds the terminal answered " + resp.Status)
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
	i := slices.IndexFunc(list, func(a domain.Ask) bool { return a.ID == ask })
	switch {
	case i < 0:
		http.Error(w, "no such ask", http.StatusNotFound)
	case !list[i].Answered || (list[i].Delivery != domain.AnswerUndelivered && list[i].Delivery != domain.AnswerDue):
		http.Error(w, "only an answer that did not reach the agent is sent again", http.StatusConflict)
	default:
		got, err := s.deliver(r.Context(), list[i], personOf(r.Context()))
		s.writeAsk(w, r, got, err)
	}
}
