package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// What a person reads when a reply was not posted, on the task and in what the agent is told.
const (
	// ReplyUnconfirmed is a post Slack took or not without saying: a timeout, a server error or an answer that does not
	// read. It is never posted again.
	ReplyUnconfirmed = "Slack did not confirm the post, so it may be in the thread already, and moor does not post it twice"
	// ReplyNotInChannel is a channel the bot was removed from, or never was in.
	ReplyNotInChannel = "moor's Slack app is no longer in that channel, so someone there must invite it again"
	// ReplyThreadGone is a thread whose message was deleted.
	ReplyThreadGone = "the Slack message it answers was deleted"
	// ReplyRemoved is a bot token Slack no longer takes.
	ReplyRemoved = "moor's Slack app was removed from the workspace"
	replyPosting = "another try is posting it now"
	replyLost    = "an earlier try may be in the thread already, and moor posts a reply once"
)

// replyMax is the most characters a reply's markdown_text takes.
const replyMax = 12000

// replyReasons are Slack's refusals of a post, in a person's words.
var replyReasons = map[string]string{
	"not_in_channel": ReplyNotInChannel, "channel_not_found": ReplyNotInChannel, "is_archived": "the Slack channel was archived",
	"thread_not_found": ReplyThreadGone, "message_not_found": ReplyThreadGone, "cannot_reply_to_message": ReplyThreadGone,
	"token_revoked": ReplyRemoved, "account_inactive": ReplyRemoved, "invalid_auth": ReplyRemoved, "not_authed": ReplyRemoved,
}

// unsure are Slack's error codes that say part of the call may have been done.
var unsure = []string{"internal_error", "fatal_error", "service_unavailable", "request_timeout"}

// Claims keeps one claim on each reply's key, made before the post, so of every try and replica one posts and none posts
// twice.
type Claims interface {
	// ClaimReply claims key, or gives the claim another try made.
	ClaimReply(ctx context.Context, key string) (domain.ReplyClaim, error)
	// PostedReply keeps where the reply of key was posted.
	PostedReply(ctx context.Context, key, at string) error
	// LostReply keeps that the post of key may have been taken without an answer.
	LostReply(ctx context.Context, key string) error
	// ReleaseReply frees a claim whose post Slack refused, so a later try may post.
	ReleaseReply(ctx context.Context, key string) error
}

// Replier posts the agent's replies in the Slack thread a person wrote in, and puts the eyes on their message.
type Replier struct {
	Client
	Claims Claims
}

// place is where a line was written: its channel, the first message of its thread and its own message.
type place struct{ channel, root, ts string }

// placeOf reads a said line's Origin.Ref, channel/root/ts.
func placeOf(o domain.Origin) (place, error) {
	parts := strings.Split(o.Ref, "/")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return place{}, fmt.Errorf("%q is not a Slack message's place", o.Ref)
	}
	return place{channel: parts[0], root: parts[1], ts: parts[2]}, nil
}

// Reply posts r in the thread of the message r.To names, once by its key: it claims the key before it posts, so a post
// another try made or may have made is never made again. It gives the reply's address.
func (p *Replier) Reply(ctx context.Context, r domain.Reply) (string, error) {
	at, err := placeOf(r.To)
	if err != nil {
		return "", err
	}
	c, err := p.Claims.ClaimReply(ctx, r.Key)
	if err != nil {
		return "", fmt.Errorf("claim the reply %s: %w", r.Key, err)
	}
	switch c.State {
	case domain.ClaimPosted:
		return c.At, nil
	case domain.ClaimPosting:
		return "", held(replyPosting)
	case domain.ClaimLost:
		return "", held(replyLost)
	case domain.ClaimWon:
	}
	return p.post(ctx, r, at)
}

func held(why string) error { return &domain.SourceError{Reason: why, Err: domain.ErrReplyHeld} }

// post posts r under its claim and keeps how it went: where it is, a refusal that frees the claim, or a post Slack may
// have taken, which keeps it.
func (p *Replier) post(ctx context.Context, r domain.Reply, at place) (string, error) {
	var answer struct {
		TS string `json:"ts"`
	}
	err := p.call(ctx, "chat.postMessage", map[string]string{"channel": at.channel, "thread_ts": at.root, "markdown_text": replyText(r)}, &answer)
	keep := context.WithoutCancel(ctx)
	var e *callError
	switch {
	case err == nil:
		url := permalink(r.To.URL, at, answer.TS)
		logIf(p.Claims.PostedReply(keep, r.Key, url), "keep a posted reply", r.Key)
		return url, nil
	case errors.As(err, &e) && e.sure:
		logIf(p.Claims.ReleaseReply(keep, r.Key), "free a refused reply", r.Key)
		return "", &domain.SourceError{Reason: e.reason(), After: e.after, Err: err}
	}
	logIf(p.Claims.LostReply(keep, r.Key), "keep a lost reply", r.Key)
	return "", &domain.SourceError{Reason: ReplyUnconfirmed, Err: err}
}

func logIf(err error, what, key string) {
	if err != nil {
		slog.Warn("slack: "+what, "key", key, "err", err)
	}
}

// replyText is r's markdown_text: the words, then the links, the words cut to fit with a link to the rest.
func replyText(r domain.Reply) string {
	full := r.Full()
	if len([]rune(full)) <= replyMax {
		return full
	}
	tail := "… Read the rest in moor"
	if r.More != "" {
		tail = "… [Read the rest in moor](" + r.More + ")"
	}
	if r.Links != "" {
		tail += "\n\n" + r.Links
	}
	words := []rune(r.Text)
	keep := max(0, min(len(words), replyMax-len([]rune(tail))-2))
	return strings.TrimRight(string(words[:keep]), " \n") + "\n\n" + tail
}

// permalink is the address of the reply at ts in the thread at: the mention's address with the reply's time.
func permalink(mention string, at place, ts string) string {
	base, _, found := strings.Cut(mention, "/archives/")
	if !found {
		return "slack:" + at.channel + "/" + ts
	}
	return base + "/archives/" + at.channel + "/p" + strings.ReplaceAll(ts, ".", "") + "?thread_ts=" + at.root + "&cid=" + at.channel
}

// Acknowledge puts the eyes on the message o names, once: a reaction already there is done.
func (p *Replier) Acknowledge(ctx context.Context, o domain.Origin) error {
	at, err := placeOf(o)
	if err != nil {
		return err
	}
	err = p.call(ctx, "reactions.add", map[string]string{"channel": at.channel, "timestamp": at.ts, "name": "eyes"}, nil)
	if e, ok := errors.AsType[*callError](err); ok && e.code == "already_reacted" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("react to %s: %w", o.Ref, err)
	}
	return nil
}

// callError is a Web API call that failed. sure says Slack did not do it: a refusal, a rate limit, or no token.
type callError struct {
	method string
	code   string
	status int
	after  time.Duration
	sure   bool
	err    error
}

func (e *callError) Error() string {
	switch {
	case e.err != nil:
		return e.method + ": " + e.err.Error()
	case e.code != "":
		return e.method + ": " + e.code
	}
	return e.method + ": HTTP " + strconv.Itoa(e.status)
}

func (e *callError) Unwrap() error { return e.err }

// reason is a refusal in a person's words.
func (e *callError) reason() string {
	switch {
	case errors.Is(e.err, domain.ErrNotFound):
		return "the organisation has no secret named slack"
	case e.err != nil:
		return "the secret slack could not be read"
	case e.status == http.StatusTooManyRequests && e.after > 0:
		return "Slack asked moor to wait " + strconv.Itoa(int(e.after/time.Second)) + " seconds before posting again"
	case e.status == http.StatusTooManyRequests:
		return "Slack asked moor to wait before posting again"
	}
	if why, ok := replyReasons[e.code]; ok {
		return why
	}
	return "Slack refused it: " + e.code
}

// call calls a Web API method with args as JSON and reads the answer into out, nil to read none.
func (c *Client) call(ctx context.Context, method string, args, out any) error {
	token, err := c.Token(ctx)
	if err != nil {
		return &callError{method: method, sure: true, err: err}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.API+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("slack request %s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &callError{method: method, err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	return answered(method, resp, out)
}

// answered reads Slack's answer to method: a rate limit, a server error, or its ok and error code.
func answered(method string, resp *http.Response, out any) error {
	if resp.StatusCode == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &callError{method: method, code: "ratelimited", status: resp.StatusCode, after: time.Duration(secs) * time.Second, sure: true}
	}
	var raw json.RawMessage
	var doc struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if resp.StatusCode >= http.StatusInternalServerError || json.NewDecoder(resp.Body).Decode(&raw) != nil || json.Unmarshal(raw, &doc) != nil {
		return &callError{method: method, status: resp.StatusCode}
	}
	if !doc.OK {
		return &callError{method: method, code: doc.Error, status: resp.StatusCode, sure: !slices.Contains(unsure, doc.Error)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &callError{method: method, status: resp.StatusCode, err: err}
	}
	return nil
}
