package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

// Source is the event source this adapter serves, and the source of every Inbound it reads.
const Source domain.EventSource = "slack"

// The Socket Mode message types that carry work, which Slack calls envelopes, and the ones that do not.
const (
	typeHello      = "hello"
	typeDisconnect = "disconnect"
)

const (
	// AckWithin is how long Handle has to store an envelope before the socket gives up on it unacknowledged. Slack's
	// Events API and interactivity pages give an app three seconds to acknowledge; the Socket Mode page names no other
	// number. Past it Slack sends the envelope again, possibly to another replica.
	AckWithin = 3 * time.Second
	// readLimit is the largest message read off the link, well over what a block_actions payload weighs.
	readLimit = 4 << 20
	// longestRetryAfter bounds how long Slack's own Retry-After may hold the socket off.
	longestRetryAfter = 5 * time.Minute
)

// Envelope is one Socket Mode message that asks for work: an event Slack sends, a button pressed, a slash command.
// Type is Slack's own name for it, events_api or interactive, and Payload is what it carries, not yet read.
type Envelope struct {
	ID      string
	Type    string
	Payload json.RawMessage
}

// Backoff is how long the socket waits between tries to open a link: Min first, doubling each try up to Max. Zero
// values wait a second and then at most half a minute.
type Backoff struct{ Min, Max time.Duration }

// Delay is the wait before the try after attempt failed ones.
func (b Backoff) Delay(attempt int) time.Duration {
	lo, hi := b.Min, b.Max
	if lo <= 0 {
		lo = time.Second
	}
	if hi <= 0 {
		hi = max(lo, 30*time.Second)
	}
	hi = max(hi, lo)
	d := lo
	for range attempt {
		if d >= hi {
			break
		}
		d *= 2
	}
	return min(d, hi)
}

// Socket keeps one Socket Mode link to Slack and hands each envelope on it to Handle. Slack sends each envelope to one
// of an app's open links, so every replica runs its own Socket. API is the Web API's address, ending in a slash, and
// Token reads the app-level token (xapp-) at each try to open a link.
type Socket struct {
	API   string
	HTTP  *http.Client
	Token func(ctx context.Context) (string, error)
	// Handle stores one envelope, one at a time in the order they came, and the socket acknowledges it only when Handle
	// returns nil. So a delivery is acknowledged once it is kept, and an error or a crash before that leaves it to
	// Slack to send again. Handle does no more than keep it: its context ends after AckWithin.
	Handle  func(ctx context.Context, env Envelope) error
	Backoff Backoff
	// Greeted is told each time Slack greets a new link, nil for none.
	Greeted func(ctx context.Context)
	// Down is told each time a try to open a link ends before Slack greeted it, nil for none. Run tries again all the
	// same, after the backoff.
	Down func(ctx context.Context)
	// Wait pauses between tries and returns the context's error if it ends first. Nil waits for the delay. A test sets
	// it to read the delays.
	Wait func(ctx context.Context, d time.Duration) error
	// Rand spreads each backoff by up to half again, so replicas that lost Slack together come back apart. Nil draws
	// from a source seeded per process.
	Rand *rand.Rand
}

// Run keeps the link open until ctx ends, which closes it and makes Run return nil once the envelope in hand is handled. A
// link that drops, or that Slack asks to be replaced, is replaced through a new address after a backoff. Run returns an
// error a person can read, through domain.SourceReason, when Slack refuses the token or there is none, since trying
// again would not change the answer.
func (s *Socket) Run(ctx context.Context) error {
	for attempt := 0; ; attempt++ {
		up, err := s.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if _, refused := errors.AsType[*domain.SourceError](err); refused {
			return err
		}
		if up {
			attempt = 0
		} else if s.Down != nil {
			s.Down(ctx)
		}
		if s.pause(ctx, s.delay(attempt, err)) != nil {
			return nil
		}
	}
}

// delay is the spread backoff, or Slack's Retry-After when that is longer.
func (s *Socket) delay(attempt int, err error) time.Duration {
	d := s.Backoff.Delay(attempt)
	d += s.spread(d / 2)
	if e, ok := errors.AsType[*apiError](err); ok {
		d = max(d, min(e.RetryAfter, longestRetryAfter))
	}
	return d
}

func (s *Socket) spread(most time.Duration) time.Duration {
	if most <= 0 {
		return 0
	}
	if s.Rand == nil {
		return rand.N(most + 1) //nolint:gosec // a backoff spread, no secret
	}
	return time.Duration(s.Rand.Int64N(int64(most) + 1))
}

func (s *Socket) pause(ctx context.Context, d time.Duration) error {
	if s.Wait != nil {
		return s.Wait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait to reconnect: %w", ctx.Err())
	}
}

// session opens one link and reads it to its end. Up says Slack greeted it, which is what makes it a link that worked.
func (s *Socket) session(ctx context.Context) (up bool, err error) {
	link, err := s.open(ctx)
	if err != nil {
		return false, err
	}
	ws, _, err := websocket.Dial(ctx, link, nil)
	if err != nil {
		return false, fmt.Errorf("dial the Socket Mode link: %w", err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(readLimit)
	return s.read(ctx, ws)
}

// frame is the part of a Socket Mode message that tells what to do with it.
type frame struct {
	Type       string          `json:"type"`
	EnvelopeID string          `json:"envelope_id"`
	Payload    json.RawMessage `json:"payload"`
}

// read takes messages off the link until it ends: a disconnect message ends it with no error, so the caller opens a
// new one.
func (s *Socket) read(ctx context.Context, ws *websocket.Conn) (up bool, err error) {
	for {
		m, err := nextFrame(ctx, ws)
		if err != nil {
			return up, err
		}
		switch {
		case m.Type == typeHello:
			up = true
			s.greet(ctx)
		case m.Type == typeDisconnect:
			return up, nil
		case m.EnvelopeID != "":
			if err := s.accept(ctx, ws, m); err != nil {
				return up, err
			}
		}
	}
}

func (s *Socket) greet(ctx context.Context) {
	if s.Greeted != nil {
		s.Greeted(ctx)
	}
}

// nextFrame reads the next message off the link that is JSON, which Slack's all are.
func nextFrame(ctx context.Context, ws *websocket.Conn) (frame, error) {
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return frame{}, fmt.Errorf("read the Socket Mode link: %w", err)
		}
		var m frame
		if json.Unmarshal(data, &m) == nil {
			return m, nil
		}
	}
}

// accept hands an envelope to Handle and acknowledges it by its id once Handle kept it. An envelope Handle did not keep
// is left unacknowledged, and the link stays open for the next.
func (s *Socket) accept(ctx context.Context, ws *websocket.Conn, m frame) error {
	kept, cancel := context.WithTimeout(ctx, AckWithin)
	err := s.Handle(kept, Envelope{ID: m.EnvelopeID, Type: m.Type, Payload: m.Payload})
	cancel()
	if err != nil {
		return nil
	}
	ack, _ := json.Marshal(map[string]string{"envelope_id": m.EnvelopeID})
	if err := ws.Write(ctx, websocket.MessageText, ack); err != nil {
		return fmt.Errorf("acknowledge envelope %s: %w", m.EnvelopeID, err)
	}
	return nil
}

// open asks for the address of a new link, which works once. A refused token, a missing one or one that does not open
// is an error with a reason a person reads; any other trouble is plain, and Run tries again.
func (s *Socket) open(ctx context.Context) (string, error) {
	token, err := s.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return "", failed(domain.SlackNoToken, fmt.Errorf("the slack app-level token: %w", err))
	}
	if errors.Is(err, domain.ErrUnreadableSecret) {
		return "", failed(domain.SlackUnreadableToken, fmt.Errorf("the slack app-level token: %w", err))
	}
	if err != nil {
		return "", fmt.Errorf("read the slack app-level token: %w", err)
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := (apiClient{base: s.API, hc: s.HTTP}).call(ctx, token, "apps.connections.open", nil, &out); err != nil {
		if e, ok := errors.AsType[*apiError](err); ok && e.refused() {
			return "", failed("Slack refused the app-level token: "+e.hint(), err)
		}
		return "", err
	}
	if out.URL == "" {
		return "", errors.New("apps.connections.open gave no link address")
	}
	return out.URL, nil
}

// apiClient calls Slack's Web API with form-encoded bodies, which every method takes.
type apiClient struct {
	base string
	hc   *http.Client
	// held, when set, is told the scopes the token holds, as each answer says them in X-OAuth-Scopes.
	held func(ctx context.Context, scopes []string)
}

var defaultHTTP = &http.Client{Timeout: 30 * time.Second}

// apiError is a Web API call Slack answered with an error, or with an HTTP status other than 200.
type apiError struct {
	Method     string
	Code       string
	Status     int
	RetryAfter time.Duration
	// Needed is the scopes a missing_scope answer names, comma separated, any one of which the call takes.
	Needed string
}

func (e *apiError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("slack %s answered HTTP %d", e.Method, e.Status)
	}
	return fmt.Sprintf("slack %s answered %s", e.Method, e.Code)
}

// refused is true when the answer says the token will not do, as opposed to Slack being busy or down.
func (e *apiError) refused() bool {
	if e.Code == "" || e.Status == http.StatusTooManyRequests || e.Status >= http.StatusInternalServerError {
		return false
	}
	switch e.Code {
	case "ratelimited", "internal_error", "fatal_error", "service_unavailable", "request_timeout":
		return false
	}
	return true
}

// hint is what a refusal means for the token, in a person's words.
func (e *apiError) hint() string {
	switch e.Code {
	case "invalid_auth", "not_authed":
		return "the token is not valid"
	case "token_revoked":
		return "the token was revoked"
	case "token_expired":
		return "the token has expired"
	case "account_inactive":
		return "the app or its workspace is no longer active"
	case "not_allowed_token_type":
		return "this is not an app-level token, which starts with xapp-"
	case "missing_scope":
		return "the token needs the connections:write scope"
	}
	return "Slack answered " + e.Code
}

// call posts the form to the method with the token and reads the answer into out. A nil out reads none.
func (c apiClient) call(ctx context.Context, token, method string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+method, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("slack %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	hc := c.hc
	if hc == nil {
		hc = defaultHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("slack %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if scopes := resp.Header.Get("X-OAuth-Scopes"); c.held != nil && scopes != "" {
		c.held(ctx, strings.Split(scopes, ","))
	}
	var body struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	raw := json.RawMessage{}
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	_ = json.Unmarshal(raw, &body)
	if resp.StatusCode != http.StatusOK || !body.OK {
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &apiError{Method: method, Code: body.Error, Status: resp.StatusCode, RetryAfter: time.Duration(secs) * time.Second, Needed: body.Needed}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("slack %s answered something unreadable: %w", method, err)
	}
	return nil
}
