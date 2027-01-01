package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxesStreamTellsOfABoxThatChanges(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	b := a.peer()
	held, db := a.holding()
	page := a.do(get("Mia", "/boxes"))
	stamp := between(t, page.body, `sse-connect="/api/boxes/events?since=`, `"`)
	page.has(t, http.StatusOK, `hx-trigger="sse:boxes[`, `hx-get="/api/boxes"`, `data-behaviour="holds-refresh"`)
	changes := streamOf(t, b.handler, "/api/boxes/events?since="+stamp, nil)
	quiet(t, changes, 1500*time.Millisecond)
	if err := db.SetBoxState(context.Background(), held.Key, held.Host, domain.HeldBoxAsleep, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := next(t, changes)
	if f.typ != "boxes" || f.data == "" || f.data == stamp {
		t.Errorf("boxes event = %+v, stamp was %q", f, stamp)
	}
	rows := a.do(hx(get("Mia", "/api/boxes")))
	rows.has(t, http.StatusOK, `id="box-api"`, "asleep", `id="setlead"`)
	rows.lacks(t, "<html")
	if got := rows.header.Get("Vary"); !strings.Contains(got, "HX-Request") {
		t.Errorf("Vary = %q, the same URL answers JSON and a fragment", got)
	}
	a.do(get("Mia", "/api/boxes")).has(t, http.StatusOK, `"boxes"`)
	stale := streamOf(t, b.handler, "/api/boxes/events?since=0.0", nil)
	if f := next(t, stale); f.typ != "boxes" {
		t.Errorf("a stream opened with an old stamp must tell at once, got %+v", f)
	}
	a.do(get("", "/api/boxes/events")).has(t, http.StatusUnauthorized)
}
