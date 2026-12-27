// Package slack posts a saved task's announcements to a Slack channel with chat.postMessage.
package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// API is Slack's Web API address.
const API = "https://slack.com/api/"

// Client posts as the bot whose token Token reads at each post. API is Slack's Web API address, ending in a slash.
type Client struct {
	API   string
	HTTP  *http.Client
	Token func(ctx context.Context) (string, error)
}

// Announce posts a to channel as one message.
func (c *Client) Announce(ctx context.Context, channel string, a domain.Announcement) error {
	token, err := c.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return failed("the organisation has no secret named slack", fmt.Errorf("the slack bot token: %w", err))
	}
	if err != nil {
		return failed("the secret slack could not be read", fmt.Errorf("the slack bot token: %w", err))
	}
	body, err := json.Marshal(Message(channel, a))
	if err != nil {
		return fmt.Errorf("encode the slack message: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.API+"chat.postMessage", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("slack request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return failed("Slack could not be reached", fmt.Errorf("post to slack: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	var reply struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return failed("Slack answered "+resp.Status, fmt.Errorf("slack answered %s with no JSON: %w", resp.Status, err))
	}
	if !reply.OK {
		return failed(refusalWords(reply.Error, reply.Needed), fmt.Errorf("slack refused the post to %s: %w", channel, errors.New(reply.Error)))
	}
	return nil
}

// refusalWords is Slack's refusal of the post in a person's words.
func refusalWords(code, needed string) string {
	if code == "missing_scope" {
		return scopeWords(needed)
	}
	return "Slack answered " + code
}

// failed is err with the reason a person reads on the task.
func failed(reason string, err error) error {
	return &domain.SourceError{Reason: reason, Err: err}
}

type message struct {
	Channel string  `json:"channel"`
	Text    string  `json:"text"`
	Blocks  []block `json:"blocks"`
}

type block struct {
	Type string   `json:"type"`
	Text *text    `json:"text,omitempty"`
	Rows [][]cell `json:"rows,omitempty"`
}

type text struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type cell struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Message is the chat.postMessage body of a in channel: a section line and, for rows, one table block of the case
// table's header and those rows, each filled or cut to the header's width.
func Message(channel string, a domain.Announcement) any {
	line := "*" + escape(a.Repo.Name()) + "* · " + escape(string(a.Spec))
	if a.Failure != "" {
		line += " failed: " + escape(a.Failure)
	} else {
		line += " · " + a.Tally()
	}
	line += " · <" + a.URL + "|Open in moor>"
	m := message{Channel: channel, Text: line, Blocks: []block{{Type: "section", Text: &text{Type: "mrkdwn", Text: line}}}}
	if len(a.Rows) == 0 {
		return m
	}
	rows := [][]cell{cells(a.Header, len(a.Header))}
	for _, r := range a.Rows {
		rows = append(rows, cells(r.Cells, len(a.Header)))
	}
	m.Blocks = append(m.Blocks, block{Type: "table", Rows: rows})
	return m
}

func cells(texts []string, width int) []cell {
	out := make([]cell, width)
	for i := range out {
		out[i] = cell{Type: "raw_text"}
		if i < len(texts) {
			out[i].Text = texts[i]
		}
	}
	return out
}

// escape makes text literal in Slack's mrkdwn, which reads &, < and > as markup.
func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
