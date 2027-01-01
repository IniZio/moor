package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// peerSayWait bounds a line typed through the replica that holds the task's link, and peerSeatWait the question of who
// holds its keyboard, which a page waits on.
const (
	peerSayWait  = 30 * time.Second
	peerSeatWait = 2 * time.Second
)

// keyboardHeader names who holds the keyboard on a line refused for it; a replica older than the answer queue sends none.
const keyboardHeader = "X-Moor-Keyboard"

// typeHopHeader marks every answer of the type hop, so a 404 without it is a replica of an older build, which has no
// such hop, and a 404 with it a task whose terminal that replica does not know.
const typeHopHeader = "X-Moor-Type-Hop"

// heldHeader marks a typed line the runner held for an agent not ready for input.
const heldHeader = "X-Moor-Held"

// peers reaches the other portal replicas with the secret they share.
type peers struct{ secret string }

// SayAt posts text to the input hop target of the replica that holds the link, as by, and says whether the runner
// held it.
func (p peers) SayAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error) {
	return p.typeAt(ctx, holder, id, "/input", by, text)
}

// TypeAt posts a line moor wrote to the type hop target of the replica that holds the link, which keeps no message of
// it, and says whether the runner held it. A replica of an older build, which has no type hop, gets it through the
// input hop, which keeps it there as by's message.
func (p peers) TypeAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error) {
	held, err := p.typeAt(ctx, holder, id, "/type", by, text)
	if errors.Is(err, errNoTypeHop) {
		return p.SayAt(ctx, holder, id, by, text)
	}
	return held, err
}

// errNoTypeHop is a 404 from a replica of an older build, which has no type hop.
var errNoTypeHop = errors.New("the replica that holds the terminal has no type hop")

// typeAt posts text to the task's hop target sub, "/input" or "/type"; an older build answers "/type" 404.
func (p peers) typeAt(ctx context.Context, holder string, id domain.TaskID, sub string, by domain.Person, text string) (bool, error) {
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := p.request(ctx, http.MethodPost, holder, "/internal/terminal/"+string(id)+sub, by, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: peerSayWait}).Do(req)
	if err != nil {
		slog.WarnContext(ctx, "type through the replica that holds the link", "task", id, "err", err)
		return false, errNoPeer
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound && sub == "/type" && resp.Header.Get(typeHopHeader) == "" {
		return false, errNoTypeHop
	}
	return resp.Header.Get(heldHeader) != "", typedRefusal(resp)
}

func (p peers) request(ctx context.Context, method, holder, path string, by domain.Person, body io.Reader) (*http.Request, error) {
	u, err := url.Parse(holder)
	if p.secret == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errNoPeer
	}
	target := url.URL{Scheme: u.Scheme, Host: u.Host, Path: path}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("reach %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.secret)
	req.Header.Set(peerPerson, string(by))
	return req, nil
}

// SeatAt asks the replica at holder, which holds task id's link, who holds its keyboard, as by. A replica that cannot
// be asked, or does not answer, names nobody.
func (p peers) SeatAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person) (domain.Person, string) {
	var seat seatAnswer
	p.ask(ctx, holder, id, "/keyboard", by, &seat)
	return seat.Person, seat.Name
}

// HereAt asks the replica at holder, which holds id's link, who holds id's screen and who has ssh open into it, as by.
// A replica that cannot be asked, or does not answer, names nobody.
func (p peers) HereAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person) hereAnswer {
	var here hereAnswer
	if !p.ask(ctx, holder, id, "/here", by, &here) {
		return hereAnswer{}
	}
	return here
}

// ask gets id's hop target sub from the replica at holder, as by, into out, and says whether it answered.
func (p peers) ask(ctx context.Context, holder string, id domain.TaskID, sub string, by domain.Person, out any) bool {
	req, err := p.request(ctx, http.MethodGet, holder, "/internal/terminal/"+string(id)+sub, by, http.NoBody)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: peerSeatWait}).Do(req)
	if err != nil {
		slog.WarnContext(ctx, "ask the replica that holds the link", "task", id, "ask", sub, "err", err)
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, maxTyped)).Decode(out) == nil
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
		return conversation.SeatHeld(resp.Header.Get(keyboardHeader))
	case resp.Header.Get(relinkHeader) != "":
		return conversation.Refusal(conversation.RunnerReconnecting)
	case json.NewDecoder(io.LimitReader(resp.Body, maxTyped)).Decode(&refused) == nil && refused.Error != "":
		return conversation.Refusal(refused.Error)
	}
	return conversation.Refusal("the replica that holds the terminal answered " + resp.Status)
}
