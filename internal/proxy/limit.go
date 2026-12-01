package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// lasting is how far off a limit's end must be before the task shows a wait. The Claude API's rate limits are per
// minute and refill continuously, so a refusal that lifts within a minute is a burst the client retries through.
const lasting = time.Minute

const maxLimitBody = 64 << 10

// Limit is a model host's refusal read as a usage limit. Until is zero when the answer gave no time. Lasting is the
// answer itself saying the limit holds past a burst.
type Limit struct {
	Until   time.Time
	Lasting bool
}

// Recogniser reads a model host's answer that is no success: its status, its headers and, for an uncompressed 429,
// its error body. It keeps none of them. limited is false for an answer that is no usage limit.
type Recogniser func(status int, h http.Header, body []byte, now time.Time) (l Limit, limited bool)

var claudeResets = []string{
	"anthropic-ratelimit-requests-reset", "anthropic-ratelimit-tokens-reset",
	"anthropic-ratelimit-input-tokens-reset", "anthropic-ratelimit-output-tokens-reset",
}

// ClaudeLimit reads the Claude API's 429. Its retry-after, in seconds, or else the latest reset header, is the limit's
// end. A monthly spend cap carries neither and says so in error.details.error_code.
func ClaudeLimit(status int, h http.Header, body []byte, now time.Time) (Limit, bool) {
	if status != http.StatusTooManyRequests {
		return Limit{}, false
	}
	l := Limit{Until: claudeUntil(h, now)}
	var e struct {
		Error struct {
			Details struct {
				Code string `json:"error_code"`
			} `json:"details"`
		} `json:"error"`
	}
	spent := json.Unmarshal(body, &e) == nil && e.Error.Details.Code == "enforced_spend_limit_reached"
	l.Lasting = spent || l.Until.Sub(now) > lasting
	return l, true
}

func claudeUntil(h http.Header, now time.Time) time.Time {
	if s, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); err == nil && s > 0 {
		return now.Add(time.Duration(s) * time.Second).UTC().Truncate(time.Second)
	}
	var until time.Time
	for _, name := range claudeResets {
		if at, err := time.Parse(time.RFC3339, h.Get(name)); err == nil && at.After(until) {
			until = at.UTC().Truncate(time.Second)
		}
	}
	return until
}

// limitState is what the desk proxy has told the portal of its model host's limit. since is the first limit answer
// with no success after it. sent is false until the first report, so the first success clears a wait a restart left.
type limitState struct {
	mu    sync.Mutex
	since time.Time
	sent  bool
	last  wire.ModelLimitReport
}

func (p *Proxy) watchLimit(ctx *goproxy.ProxyCtx, host string, rule domain.Rule) {
	if !p.cfg.Model(rule) {
		return
	}
	next := ctx.RoundTripper
	ctx.RoundTripper = goproxy.RoundTripperFunc(func(r *http.Request, c *goproxy.ProxyCtx) (*http.Response, error) {
		resp, err := next.RoundTrip(r, c)
		if err != nil {
			return resp, err //nolint:wrapcheck // the round trip's own answer, which goproxy handles as before
		}
		if resp.StatusCode/100 == 2 {
			p.answered()
		} else if l, limited := p.cfg.Limit(resp.StatusCode, resp.Header, errorBody(resp), p.cfg.Now()); limited {
			p.limited(host, l)
		}
		return resp, nil
	})
}

// errorBody reads the start of a 429's body for the recogniser and puts it back in front of the rest for the client.
func errorBody(resp *http.Response) []byte {
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Content-Encoding") != "" || resp.Body == nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxLimitBody))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(b), resp.Body), resp.Body}
	return b
}

func (p *Proxy) limited(host string, l Limit) {
	s := &p.limit
	s.mu.Lock()
	defer s.mu.Unlock()
	now := p.cfg.Now()
	if s.since.IsZero() {
		s.since = now
	}
	if !l.Lasting && now.Sub(s.since) <= lasting {
		return
	}
	in := wire.ModelLimitReport{Host: host, Until: l.Until}
	held := s.last.Host == host && !s.last.Cleared && s.last.Until.IsZero() == in.Until.IsZero() &&
		s.last.Until.Sub(in.Until).Abs() < lasting
	if !s.sent || !held {
		s.send(p, in)
	}
}

func (p *Proxy) answered() {
	s := &p.limit
	s.mu.Lock()
	defer s.mu.Unlock()
	s.since = time.Time{}
	if !s.sent || !s.last.Cleared {
		s.send(p, wire.ModelLimitReport{Host: s.last.Host, Cleared: true})
	}
}

// send reports in and keeps it as told only once the portal took it, so a failed report is sent again next time.
func (s *limitState) send(p *Proxy, in wire.ModelLimitReport) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.call(ctx, http.MethodPost, "/internal/tasks/"+url.PathEscape(p.cfg.Task)+"/model-limit", in, nil); err != nil {
		p.cfg.Log.Warn("report model limit", "host", in.Host, "cleared", in.Cleared, "err", err)
		return
	}
	s.sent, s.last = true, in
}
