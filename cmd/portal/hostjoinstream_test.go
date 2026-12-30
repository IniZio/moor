package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A host that /join.sh gets approved is added by the same redeem of the approval that this test drives, since the
// script only starts moor-runner join, which asks for the approval. The Hosts page needs nothing from the dialog to show it.
func TestAHostApprovedFromItsOwnShellShowsOnAnOpenHostsPageWithoutAReload(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	b := oidcSignedIn(t, a, m, "ana@example.com")
	page := b.call(get("", "/hosts"))
	page.has(t, http.StatusOK, `sse-connect="/api/hosts/events?since=`)
	stamp := between(t, page.body, `sse-connect="/api/hosts/events?since=`, `"`)
	var cookies []string
	for _, c := range b.cookies {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	changes := streamOf(t, a.handler, "/api/hosts/events?since="+stamp, map[string]string{"Cookie": strings.Join(cookies, "; ")})
	quiet(t, changes, 500*time.Millisecond)

	s := startHost(t, a, "box-1 (amd64, 8 processors)")
	b.decide("approve", s.UserCode).has(t, http.StatusOK, "Host approved")
	quiet(t, changes, 500*time.Millisecond)
	pollHost(a, s.DeviceCode).has(t, http.StatusOK)

	if f := next(t, changes); f.typ != "hosts" || f.data == stamp {
		t.Errorf("hosts event = %+v, stamp was %q", f, stamp)
	}
	rows := b.call(hx(get("", "/api/hosts")))
	rows.has(t, http.StatusOK, "Joining")
}
