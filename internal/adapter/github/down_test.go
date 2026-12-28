package github_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestACommentCallSaysHowGitHubFailedItAndWhetherToTryAgain(t *testing.T) {
	for name, c := range map[string]struct {
		outage githubtest.Outage
		reason string
		down   bool
		after  time.Duration
		dated  bool
	}{
		"no server":         {outage: githubtest.Outage{Status: 503}, reason: "GitHub answered 503", down: true},
		"bad gateway":       {outage: githubtest.Outage{Status: 502}, reason: "GitHub answered 502", down: true},
		"gateway timeout":   {outage: githubtest.Outage{Status: 504, RetryAfter: "7"}, reason: "GitHub answered 504", down: true, after: 7 * time.Second},
		"a date to wait to": {outage: githubtest.Outage{Status: 503}, reason: "GitHub answered 503", down: true, after: time.Minute, dated: true},
		"broken off":        {outage: githubtest.Outage{}, reason: "the connection to GitHub broke off", down: true},
		"refused":           {outage: githubtest.Outage{Status: 403}, reason: "GitHub answered 403, No server is currently available"},
		"its own fault":     {outage: githubtest.Outage{Status: 500}, reason: "GitHub answered 500"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			at := domain.DeliveryTarget{Ref: "example-org/shop-web#90"}
			// Go's transport repeats a read whose reused connection broke, so the outage outlasts that.
			c.outage.N = 20
			start := time.Now()
			if c.dated {
				c.outage.RetryAfter = start.Add(c.after).UTC().Format(http.TimeFormat)
			}
			r.fake.Break(c.outage)
			_, _, find := r.adapter.Find(context.Background(), at)
			_, post := r.adapter.Post(context.Background(), at, "x")
			edit := r.adapter.Edit(context.Background(), at, "1", "x")
			atLeast, atMost := waitBounds(c.outage.RetryAfter, c.after, start, time.Now())
			want := domain.SourceError{Reason: c.reason, Down: c.down}
			for verb, err := range map[string]error{"find": find, "post": post, "edit": edit} {
				saysOutage(t, verb, err, want, atLeast, atMost)
			}
		})
	}
}

func saysOutage(t *testing.T, verb string, err error, want domain.SourceError, atLeast, atMost time.Duration) {
	t.Helper()
	got, ok := errors.AsType[*domain.SourceError](err)
	if !ok || got.Reason != want.Reason || got.Down != want.Down || got.After < atLeast || got.After > atMost {
		t.Errorf("%s: %#v, want %q down %v after %v to %v", verb, got, want.Reason, want.Down, atLeast, atMost)
	}
}

// waitBounds is the wait a call between start and end must report: a dated Retry-After counts from the moment the call
// read it, so the wait is at most the date less start and at least the date less end.
func waitBounds(header string, after time.Duration, start, end time.Time) (time.Duration, time.Duration) {
	at, err := http.ParseTime(header)
	if err != nil {
		return after, after
	}
	return max(at.Sub(end), 0), at.Sub(start)
}

func TestAPushOfPicturesSaysWhenGitHubIsDown(t *testing.T) {
	r := newRig(t)
	for reason, outage := range map[string]githubtest.Outage{
		"GitHub answered 503":                {N: 20, Status: http.StatusServiceUnavailable, RetryAfter: "7"},
		"the connection to GitHub broke off": {N: 20},
	} {
		r.fake.Break(outage)
		_, err := r.adapter.StorePictures(context.Background(), shopTarget, "PR evidence", []domain.PictureFile{{Path: "a.png", Body: []byte("x")}})
		got, ok := errors.AsType[*domain.SourceError](err)
		if !ok || got.Reason != reason || !got.Down || (outage.RetryAfter != "") != (got.After == 7*time.Second) {
			t.Errorf("error %v, want %q, down", err, reason)
		}
	}
}
