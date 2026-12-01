package proxy_test

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// limitRig is a desk proxy whose rule named model reaches a fake model host, which answers each request with the
// next answer queued, and a portal that keeps each model-limit report.
type limitRig struct {
	*rig
	host    string
	mu      sync.Mutex
	answers []answer
	got     []wire.ModelLimitReport
	now     time.Time
}

type answer struct {
	status int
	header http.Header
	body   string
}

func newLimitRig(t *testing.T) *limitRig {
	t.Helper()
	l := &limitRig{now: time.Date(2026, 12, 1, 12, 31, 0, 0, time.UTC)}
	up := httptest.NewServer(http.HandlerFunc(l.answer))
	t.Cleanup(up.Close)
	l.host = hostPort(up)
	pol := policy(1, rule("model", l.host, "*"), rule("other", localhost(up), "*"))
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/policy/7":
			_ = json.NewEncoder(w).Encode(pol)
		case "/internal/tasks/7/model-limit":
			var in wire.ModelLimitReport
			if r.Header.Get("Authorization") != "Bearer "+token || json.NewDecoder(r.Body).Decode(&in) != nil {
				http.Error(w, "no", http.StatusBadRequest)
				return
			}
			l.mu.Lock()
			l.got = append(l.got, in)
			l.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(portal.Close)
	l.rig = newRig(t, wire.Policy{}, func(c *proxy.Config) {
		c.Portal = portal.URL
		c.Model = func(r domain.Rule) bool { return r.Name == "model" }
		c.Now = l.clock
	})
	return l
}

func (l *limitRig) clock() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

func (l *limitRig) answer(w http.ResponseWriter, _ *http.Request) {
	l.mu.Lock()
	a := answer{status: http.StatusOK, body: "{}"}
	if len(l.answers) > 0 {
		a, l.answers = l.answers[0], l.answers[1:]
	}
	l.mu.Unlock()
	for k, v := range a.header {
		w.Header()[k] = v
	}
	w.WriteHeader(a.status)
	_, _ = w.Write([]byte(a.body))
}

func (l *limitRig) call(t *testing.T, host string, step time.Duration, a answer) int {
	t.Helper()
	l.mu.Lock()
	l.now = l.now.Add(step)
	l.answers = append(l.answers, a)
	l.mu.Unlock()
	resp, body := do(t, l.client, http.MethodPost, "http://"+host+"/v1/messages", nil)
	if a.body != "" && body != a.body {
		t.Errorf("the client read %q, not the host's answer %q", body, a.body)
	}
	return resp.StatusCode
}

func (l *limitRig) limits() []wire.ModelLimitReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []wire.ModelLimitReport
	for _, r := range l.got {
		if !r.Cleared {
			out = append(out, r)
		}
	}
	return out
}

func (l *limitRig) last() wire.ModelLimitReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.got) == 0 {
		return wire.ModelLimitReport{}
	}
	return l.got[len(l.got)-1]
}

func tooMany(retryAfter int) answer {
	h := http.Header{}
	if retryAfter > 0 {
		h.Set("Retry-After", strconv.Itoa(retryAfter))
	}
	return answer{status: http.StatusTooManyRequests, header: h, body: `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`}
}

var served = answer{status: http.StatusOK, body: `{"type":"message"}`}

func TestALastingLimitFromAModelHostIsReportedOnceWithItsResetAndClearedOnTheNextAnswer(t *testing.T) {
	l := newLimitRig(t)
	if got := l.call(t, l.host, 0, tooMany(1800)); got != http.StatusTooManyRequests {
		t.Fatalf("the client read %d", got)
	}
	l.call(t, l.host, 5*time.Second, tooMany(1795))
	got := l.limits()
	want := time.Date(2026, 12, 1, 13, 1, 0, 0, time.UTC)
	if name, _, _ := net.SplitHostPort(l.host); len(got) != 1 || got[0].Host != name || !got[0].Until.Equal(want) {
		t.Fatalf("limit reports %+v, want one for %s until %v", got, name, want)
	}
	l.call(t, l.host, time.Hour, served)
	if last := l.last(); !last.Cleared || len(l.limits()) != 1 {
		t.Errorf("after an answer came through the portal last heard %+v", last)
	}
}

func TestAShortRetryAfterDoesNotShowAWait(t *testing.T) {
	l := newLimitRig(t)
	l.call(t, l.host, 0, tooMany(2))
	l.call(t, l.host, 2*time.Second, tooMany(4))
	l.call(t, l.host, 4*time.Second, served)
	if got := l.limits(); len(got) != 0 {
		t.Errorf("a burst the client retried through was reported: %+v", got)
	}
}

func TestLimitAnswersWithNoAnswerBetweenForOverAMinuteShowAWaitWithNoTime(t *testing.T) {
	l := newLimitRig(t)
	l.call(t, l.host, 0, tooMany(0))
	l.call(t, l.host, 30*time.Second, tooMany(0))
	if got := l.limits(); len(got) != 0 {
		t.Fatalf("reported after 30 seconds: %+v", got)
	}
	l.call(t, l.host, 31*time.Second, tooMany(0))
	if got := l.limits(); len(got) != 1 || !got[0].Until.IsZero() {
		t.Errorf("after 61 seconds of limit answers: %+v, want one with no time", got)
	}
}

func TestASpendCapAnswerShowsAWaitAtOnceWithNoTime(t *testing.T) {
	l := newLimitRig(t)
	spent := answer{status: http.StatusTooManyRequests, body: `{"type":"error","error":{"type":"rate_limit_error","message":"You have reached your API usage limits: you will regain access on 2027-01-01 at 00:00 UTC.","details":{"error_code":"enforced_spend_limit_reached"}},"request_id":"req_1"}`}
	l.call(t, l.host, 0, spent)
	if got := l.limits(); len(got) != 1 || !got[0].Until.IsZero() {
		t.Errorf("spend cap reports %+v, want one with no time", got)
	}
}

func TestA429FromAHostThatIsNoModelHostShowsNothing(t *testing.T) {
	l := newLimitRig(t)
	_, port, _ := net.SplitHostPort(l.host)
	other := "localhost:" + port
	l.call(t, other, 0, tooMany(3600))
	l.call(t, other, 2*time.Minute, tooMany(3600))
	if got := l.limits(); len(got) != 0 {
		t.Errorf("a host no model rule covers was reported: %+v", got)
	}
}

func TestTheClaudeRecogniserReadsTheResetTimesOnlyOfA429(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("anthropic-ratelimit-tokens-reset", "2026-12-01T12:00:40Z")
	h.Set("anthropic-ratelimit-requests-reset", "2026-12-01T14:00:00Z")
	if l, limited := proxy.ClaudeLimit(http.StatusTooManyRequests, h, nil, now); !limited || !l.Lasting || !l.Until.Equal(now.Add(2*time.Hour)) {
		t.Errorf("a 429 resetting in two hours: %+v, %v", l, limited)
	}
	h.Set("anthropic-ratelimit-requests-reset", "2026-12-01T12:00:30Z")
	if l, limited := proxy.ClaudeLimit(http.StatusTooManyRequests, h, nil, now); !limited || l.Lasting {
		t.Errorf("a 429 resetting within the minute: %+v, %v", l, limited)
	}
	if _, limited := proxy.ClaudeLimit(http.StatusServiceUnavailable, h, nil, now); limited {
		t.Error("a 503 read as a limit")
	}
}
