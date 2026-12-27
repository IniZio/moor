package slack

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
)

// What a person reads when a reply was not posted, on the task and in what the agent is told.
const (
	// ReplyUnconfirmed is a post Slack took or not without saying: sent, then a timeout, a server error or an answer that
	// does not read. It is never posted again.
	ReplyUnconfirmed = "Slack did not confirm the post, so it may be in the thread already, and moor does not post it twice"
	// ReplyUnreached is a post that never reached Slack: the connection, the name or TLS failed before it was sent.
	ReplyUnreached = "moor could not reach Slack, so nothing was posted"
	// ReplyStale is an earlier try's post never confirmed within domain.ClaimStaleAfter, whose claim a later try took
	// over: its holder died, and its post may be in the thread.
	ReplyStale = "Slack did not confirm the post, so it may be in the thread already"
	// ReplyMovedToChannel is a reply Slack posted in the channel, not in the thread asked, as the thread's first message
	// is gone.
	ReplyMovedToChannel = "the Slack message it answers was deleted, so the reply went to the channel"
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
	// ClaimReply claims key at now, or gives the claim another try made: one stale at now is taken over. A zero now is the
	// claims' own clock.
	ClaimReply(ctx context.Context, key string, now time.Time) (domain.Claim, error)
	// PostedReply keeps where the reply of key was posted.
	PostedReply(ctx context.Context, key, at string) error
	// LostReply keeps that the post of key may have been taken without an answer.
	LostReply(ctx context.Context, key string) error
	// ReleaseReply frees a claim whose post Slack refused or never got, so a later try may post.
	ReleaseReply(ctx context.Context, key string) error
}

// Replier posts the agent's replies in the Slack thread a person wrote in, and puts the eyes on their message. Now, when
// set, is the clock that tells a stale claim; nil leaves it to the claims' own, the database's, which replicas share.
type Replier struct {
	Client
	Claims Claims
	Now    func() time.Time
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
// another try made or may have made is never made again, unless that try died and its claim went stale. It gives where
// the reply landed.
func (p *Replier) Reply(ctx context.Context, r domain.Reply) (domain.Posted, error) {
	at, err := placeOf(r.To)
	if err != nil {
		return domain.Posted{}, err
	}
	var now time.Time
	if p.Now != nil {
		now = p.Now()
	}
	c, err := p.Claims.ClaimReply(ctx, r.Key, now)
	if err != nil {
		return domain.Posted{}, fmt.Errorf("claim the reply %s: %w", r.Key, err)
	}
	switch c.State {
	case domain.ClaimPosted:
		return domain.Posted{At: c.At, Before: true}, nil
	case domain.ClaimPosting, domain.ClaimStale:
		return domain.Posted{}, held(replyPosting)
	case domain.ClaimLost:
		return domain.Posted{}, held(replyLost)
	case domain.ClaimTakenOver:
		got, err := p.post(ctx, r, at)
		got.Earlier = ReplyStale
		return got, err
	case domain.ClaimWon:
	}
	return p.post(ctx, r, at)
}

func held(why string) error { return &domain.SourceError{Reason: why, Err: domain.ErrReplyHeld} }

// postAnswer is what Slack answers a post: where the message landed. Its message's thread_ts is empty for a message
// posted in the channel.
type postAnswer struct {
	Channel string `json:"channel"`
	TS      string `json:"ts"`
	Message struct {
		ThreadTS string `json:"thread_ts"`
	} `json:"message"`
}

// post posts r under its claim and keeps how it went: where Slack says it landed, a refusal or a call that sent nothing,
// which frees the claim, or a post Slack may have taken, which keeps it.
func (p *Replier) post(ctx context.Context, r domain.Reply, at place) (domain.Posted, error) {
	var answer postAnswer
	err := p.call(ctx, "chat.postMessage", map[string]string{"channel": at.channel, "thread_ts": at.root, "markdown_text": replyText(r)}, &answer)
	if err == nil && answer.TS == "" {
		err = &callError{method: "chat.postMessage", code: "no ts in the answer"}
	}
	keep := context.WithoutCancel(ctx)
	out := OutcomeOf(answer.TS, err)
	switch out.Sent {
	case Posted:
		landed := place{channel: cmp.Or(answer.Channel, at.channel), root: answer.Message.ThreadTS, ts: answer.TS}
		got := domain.Posted{At: permalink(r.To.URL, landed)}
		if landed.root != at.root {
			got.Moved = ReplyMovedToChannel
		}
		logIf(p.Claims.PostedReply(keep, r.Key, got.At), "keep a posted reply", r.Key)
		return got, nil
	case NotPosted:
		logIf(p.Claims.ReleaseReply(keep, r.Key), "free a refused reply", r.Key)
		return domain.Posted{}, &domain.SourceError{Reason: out.Reason, After: out.After, Err: err}
	case Unknown:
	}
	logIf(p.Claims.LostReply(keep, r.Key), "keep a lost reply", r.Key)
	return domain.Posted{}, &domain.SourceError{Reason: out.Reason, Err: err}
}

func logIf(err error, what, key string) {
	if err != nil {
		slog.Warn("slack: "+what, "key", key, "err", err)
	}
}

// replyText is r's markdown_text: its quote, then the words, then the links, the words cut to fit with a link to the rest.
func replyText(r domain.Reply) string {
	if r.Unasked.Quote() == "" {
		return replyBody(r, replyMax)
	}
	lead := r.Unasked.Quote() + "\n\n"
	return lead + replyBody(r, max(0, replyMax-utf8.RuneCountInString(lead)))
}

// replyBody is the words of r, then its links, at most limit characters: the words cut to fit with a link to the rest.
func replyBody(r domain.Reply, limit int) string {
	full := r.Full()
	if utf8.RuneCountInString(full) <= limit {
		return full
	}
	tail := "… Read the rest in moor"
	if r.More != "" {
		tail = "… [Read the rest in moor](" + r.More + ")"
	}
	if r.Links != "" {
		tail += "\n\n" + r.Links
	}
	words := cutWords(r.Words(), max(0, limit-utf8.RuneCountInString(tail)-2))
	return strings.TrimRight(words, " \n") + "\n\n" + tail
}

// mdLink is a markdown link, [label](address).
var mdLink = regexp.MustCompile(`\[[^\]\n]*\]\([^)\s]*\)`)

// cutWords is s cut to at most n characters: at the last space or line break before the cut outside a link, else, for
// one long word, at the cut or before the link it falls in.
func cutWords(s string, n int) string {
	end := len(s)
	for i := range s {
		if n == 0 {
			end = i
			break
		}
		n--
	}
	if end == len(s) {
		return s
	}
	links := mdLink.FindAllStringIndex(s, -1)
	for i := end; i > 0; i-- {
		if (s[i] == ' ' || s[i] == '\n') && linkAround(links, i) == -1 {
			return s[:i]
		}
	}
	if start := linkAround(links, end); start > 0 {
		return s[:start]
	}
	return s[:end]
}

// linkAround is where the link of links that i falls inside starts, -1 when i is outside every one.
func linkAround(links [][]int, i int) int {
	for _, l := range links {
		if l[0] < i && i < l[1] {
			return l[0]
		}
	}
	return -1
}

// permalink is the address of the reply at its place: the mention's address with the reply's channel and time, and the
// thread it is in, none for a reply in the channel.
func permalink(mention string, at place) string {
	base, _, found := strings.Cut(mention, "/archives/")
	if !found {
		return "slack:" + at.channel + "/" + at.ts
	}
	url := base + "/archives/" + at.channel + "/p" + strings.ReplaceAll(at.ts, ".", "")
	if at.root == "" {
		return url
	}
	return url + "?thread_ts=" + at.root + "&cid=" + at.channel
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
		err = fmt.Errorf("react to %s: %w", o.Ref, err)
		if e, ok := errors.AsType[*callError](err); ok && e.code == "missing_scope" {
			return failed(e.reason(), err)
		}
		return err
	}
	return nil
}

// callError is a Web API call that failed. sure says Slack did not do it: a refusal, a rate limit, no token, or a call
// that was not sent, which unsent says.
type callError struct {
	method string
	code   string
	status int
	// needed is the scopes a missing_scope answer names, comma separated.
	needed string
	after  time.Duration
	sure   bool
	unsent bool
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
	case e.unsent:
		return ReplyUnreached
	case errors.Is(e.err, domain.ErrNotFound):
		return "the organisation has no secret named slack"
	case e.err != nil:
		return "the secret slack could not be read"
	case e.status == http.StatusTooManyRequests && e.after > 0:
		return "Slack asked moor to wait " + strconv.Itoa(int(e.after/time.Second)) + " seconds before posting again"
	case e.status == http.StatusTooManyRequests:
		return "Slack asked moor to wait before posting again"
	case e.code == "":
		return "Slack answered HTTP " + strconv.Itoa(e.status)
	case e.code == "missing_scope":
		return scopeWords(e.needed)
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
	// The request is sent once the transport wrote it whole. An error before then, such as a refused connection, a
	// name that does not resolve or a TLS handshake that failed, sent nothing. One after it, such as a timeout waiting for
	// the answer or a connection closed before it, may have been taken.
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(w httptrace.WroteRequestInfo) { sent.Store(w.Err == nil) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, c.API+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("slack request %s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		unsent := !sent.Load()
		return &callError{method: method, err: err, sure: unsent, unsent: unsent}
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
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if resp.StatusCode >= http.StatusInternalServerError || json.NewDecoder(resp.Body).Decode(&raw) != nil || json.Unmarshal(raw, &doc) != nil {
		return &callError{method: method, status: resp.StatusCode}
	}
	if !doc.OK {
		return &callError{method: method, code: doc.Error, status: resp.StatusCode, needed: doc.Needed, sure: !slices.Contains(unsure, doc.Error)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &callError{method: method, status: resp.StatusCode, err: err}
	}
	return nil
}
