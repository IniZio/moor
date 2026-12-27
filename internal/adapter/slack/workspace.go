package slack

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
)

// workspace is the workspace's address on the web, which each message's link starts with. The first line that needs it
// reads it with auth.test, as the bot, and every later line uses what was read, so the cost is one call and not one per
// message. A failed read keeps nothing: the line has no link, and the next line asks again.
type workspace struct {
	mu     sync.Mutex
	team   string
	base   string
	warned bool
}

// authTest is auth.test's answer as far as moor reads it. The documentation shows url as "https://<workspace>.slack.com/"
// and team_id as the workspace's id, and says an enterprise's workspace has an enterprise_id besides.
type authTest struct {
	URL    string `json:"url"`
	TeamID string `json:"team_id"`
}

// address is the address of the workspace team belongs to, with no closing slash, or empty when it is not known: a read that
// failed, or an event of another workspace than the token's.
func (w *workspace) address(ctx context.Context, l lookups, log *slog.Logger, team string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.base == "" {
		base, id, err := readAuthTest(ctx, l)
		if err != nil {
			if !w.warned && ctx.Err() == nil {
				cmp.Or(log, slog.Default()).Warn("slack: the workspace address could not be read, so a line has no link until it can", "err", err)
				w.warned = true
			}
			return ""
		}
		w.base, w.team, w.warned = base, id, false
	}
	if w.team != team {
		return ""
	}
	return w.base
}

// readAuthTest asks auth.test for the workspace's address, kept whole in its host as given, which is not always
// domain.slack.com: an Enterprise Grid workspace has another form.
func readAuthTest(ctx context.Context, l lookups) (base, team string, err error) {
	var out authTest
	if err := l.call(ctx, l.token, "auth.test", nil, &out); err != nil {
		return "", "", fmt.Errorf("ask auth.test: %w", err)
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || out.TeamID == "" {
		return "", "", fmt.Errorf("auth.test gave url %q and team_id %q, want an https address and a team", out.URL, out.TeamID)
	}
	return "https://" + u.Host, out.TeamID, nil
}

// link is the address of a message: its channel and time, and as Slack's permalink shows a reply in a thread, the
// thread's root and the channel in the query.
func (r *Reader) link(ctx context.Context, l lookups, team string, ev event, root string) string {
	base := r.site.address(ctx, l, r.Log, team)
	if base == "" {
		return ""
	}
	u := base + "/archives/" + ev.Channel + "/p" + strings.ReplaceAll(ev.TS, ".", "")
	if root != ev.TS {
		u += "?thread_ts=" + root + "&cid=" + ev.Channel
	}
	return u
}
