package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// peerSayWait bounds a line typed through the replica that holds the task's link.
const peerSayWait = 30 * time.Second

// keyboardHeader names who holds the keyboard on a line refused for it; a replica older than the answer queue sends none.
const keyboardHeader = "X-Moor-Keyboard"

// heldHeader marks a typed line the runner held for an agent not ready for input.
const heldHeader = "X-Moor-Held"

// peers reaches the other portal replicas with the secret they share.
type peers struct{ secret string }

// SayAt posts text to the input hop target of the replica that holds the link, as by, and says whether the runner
// held it.
func (p peers) SayAt(ctx context.Context, holder string, id domain.TaskID, by domain.Person, text string) (bool, error) {
	u, err := url.Parse(holder)
	if p.secret == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false, errNoPeer
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	target := url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/internal/terminal/" + string(id) + "/input"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("type to %s: %w", id, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.secret)
	req.Header.Set(peerPerson, string(by))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: peerSayWait}).Do(req)
	if err != nil {
		slog.WarnContext(ctx, "type through the replica that holds the link", "task", id, "err", err)
		return false, errNoPeer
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
		return conversation.SeatHeld(resp.Header.Get(keyboardHeader))
	case resp.Header.Get(relinkHeader) != "":
		return conversation.Refusal(conversation.RunnerReconnecting)
	case json.NewDecoder(io.LimitReader(resp.Body, maxTyped)).Decode(&refused) == nil && refused.Error != "":
		return conversation.Refusal(refused.Error)
	}
	return conversation.Refusal("the replica that holds the terminal answered " + resp.Status)
}
