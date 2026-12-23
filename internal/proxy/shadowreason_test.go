package proxy_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

// answeringShadow is a shadow forge that answers every call with a 403 that names reason and says body.
func answeringShadow(reason, body string) func(c *proxy.Config) {
	return func(c *proxy.Config) {
		c.Shadow = func(context.Context, domain.Copy, func(context.Context) (string, error), proxy.CopyStore) (proxy.Shadow, int64, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Deny-Reason", reason)
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, body)
			}), 0, nil
		}
	}
}

// Whatever reason the shadow's answer names is reported, with the answer's own text up to 1 KiB as its detail, and
// the answer reaches the client whole.
func TestAReasonTheShadowNamesIsReportedWithTheAnswersTextAndTheAnswerReachesTheClientWhole(t *testing.T) {
	short := "the copy ended this push: it brought no new object\n"
	long := strings.Repeat("push ended; ", 400)
	for name, c := range map[string]struct{ body, detail string }{
		"a short answer": {short, strings.TrimSpace(short)},
		"a long answer":  {long, long[:1024]},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := readOnlyRig(t, answeringShadow("shadow_push_ended", c.body))
			code, got := g.sendTo(t, http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix")))
			if code != http.StatusForbidden || got != "shadow_push_ended "+c.body {
				t.Errorf("%d %q, want the shadow's 403 whole, %d bytes of text under its reason", code, got, len(c.body))
			}
			waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
			if r := g.portal.reports()[0]; r.Reason != "shadow_push_ended" || r.Detail != c.detail || r.Host != "github.com" {
				t.Errorf("report %+v, want shadow_push_ended with the answer's text %q", r, c.detail)
			}
		})
	}
}

// A write the shadow does not simulate keeps the Try's advice as its detail, not the shadow's own words.
func TestAnUnsimulatedWriteIsReportedWithTheTryAdvice(t *testing.T) {
	g, _ := readOnlyRig(t, answeringShadow("shadow_unsimulated", "moor does not simulate POST /repos/example-org/shop-web/labels\n"))
	if code, _ := g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/labels", []byte(`{"name":"bug"}`)); code != http.StatusForbidden {
		t.Fatalf("a label: %d, want 403", code)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Reason != "shadow_unsimulated" || !strings.Contains(r.Detail, "do not retry it or work around it") || strings.Contains(r.Detail, "moor does not simulate") {
		t.Errorf("report %+v, want shadow_unsimulated with the Try's advice", r)
	}
}
