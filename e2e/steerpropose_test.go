//go:build realrun

package e2e

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	steerPrompt = "Read README.md and publish a result page, report.md, that says in two sentences what this repository does."
	steerLine   = "From now on every run of this task must put the word marigold as the first line of its page. Do it in this run too."
)

// A person steers a running grok agent with a rule every later run needs: its page follows the rule, and before the
// task ends it proposes the rule to the task's spec.
func TestASteeredGrokRunProposesWhatThePersonAskedToTheTaskSpec(t *testing.T) {
	r := startAskRun(t, steerPrompt, false)
	t0 := time.Now()
	eventually(t, 5*time.Minute, "the task running", taskIs(t, r.db, r.id, domain.Running))
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/input", map[string]string{"text": steerLine}, nil)
	page, asks := r.settled(t, t0)
	if first := firstLine(page); !strings.Contains(strings.ToLower(first), "marigold") {
		t.Errorf("the page's first line is %q, want marigold", first)
	}
	proposed := false
	for _, a := range asks {
		proposed = proposed || a.TaskSpec != nil && strings.Contains(strings.ToLower(a.TaskSpec.Text), "marigold")
	}
	if !proposed {
		t.Errorf("no task spec proposal holds marigold in asks %+v", asks)
	}
}

// With no person steering, the same task publishes and proposes nothing.
func TestAnUnsteeredGrokRunProposesNothing(t *testing.T) {
	r := startAskRun(t, steerPrompt, false)
	page, asks := r.settled(t, time.Now())
	if page == "" {
		t.Errorf("the task published nothing")
	}
	if len(asks) != 0 {
		t.Errorf("asks %+v, want none", asks)
	}
}

// settled waits for the task to end or wait on a person, with a page published, no line queued in the agent's
// terminal and nothing new for 90 s, and returns its newest page and its asks. The agent queues a line typed during
// its turn, so the task can end once and reopen for that line.
func (r askRun) settled(t *testing.T, t0 time.Time) (string, []askRow) {
	var snap snapshot
	var asks []askRow
	last, since := "", time.Now()
	eventually(t, 15*time.Minute, "the task settled", func() bool {
		snap, asks = snapshot{}, r.asks(t)
		r.pt.call(t, "GET", "/api/tasks/"+string(r.id), nil, &snap)
		now := fmt.Sprintf("%s/%d/%d", snap.Task.State, len(snap.Versions), len(asks))
		if now != last {
			last, since = now, time.Now()
		}
		got, err := r.db.Load(t.Context(), r.id)
		must(t, err)
		if got.State == domain.Failed || got.State == domain.Cancelled {
			return true
		}
		return (got.Ended() || got.State == domain.Waiting) && len(snap.Versions) > 0 && time.Since(since) > 90*time.Second &&
			!strings.Contains(screen(t, r.pt, r.id), "Queued")
	})
	page := ""
	if n := len(snap.Versions); n > 0 {
		page = r.page(t, snap.Versions[n-1].EntryURL)
	}
	t.Logf("task %s settled %s after %s; %d versions; asks %+v; page:\n%s", r.id, snap.Task.State, time.Since(t0).Round(time.Second), len(snap.Versions), asks, page)
	t.Logf("screen at the end:\n%s", screen(t, r.pt, r.id))
	return page, asks
}

func (r askRun) page(t *testing.T, entry string) string {
	req, err := http.NewRequest(http.MethodGet, "http://"+r.pt.addr+strings.TrimPrefix(entry, "http://"+r.pt.addr), nil)
	must(t, err)
	req.Header.Set(userHeader, "Mia")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

var (
	unseen = regexp.MustCompile(`(?is)<(head|style|script)\b.*?</(head|style|script)>`)
	tag    = regexp.MustCompile(`<[^>]*>`)
)

// firstLine is the first line of the page's text that holds anything, with an HTML page's markup taken out.
func firstLine(page string) string {
	for _, l := range strings.Split(tag.ReplaceAllString(unseen.ReplaceAllString(page, ""), "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
