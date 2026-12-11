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
	soon := time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)
	for name, c := range map[string]struct {
		outage  githubtest.Outage
		reason  string
		down    bool
		atLeast time.Duration
		atMost  time.Duration
	}{
		"no server":         {outage: githubtest.Outage{Status: 503}, reason: "GitHub answered 503", down: true},
		"bad gateway":       {outage: githubtest.Outage{Status: 502}, reason: "GitHub answered 502", down: true},
		"gateway timeout":   {outage: githubtest.Outage{Status: 504, RetryAfter: "7"}, reason: "GitHub answered 504", down: true, atLeast: 7 * time.Second, atMost: 7 * time.Second},
		"a date to wait to": {outage: githubtest.Outage{Status: 503, RetryAfter: soon}, reason: "GitHub answered 503", down: true, atLeast: 50 * time.Second, atMost: time.Minute},
		"broken off":        {outage: githubtest.Outage{}, reason: "the connection to GitHub broke off", down: true},
		"refused":           {outage: githubtest.Outage{Status: 403}, reason: "GitHub answered 403, No server is currently available"},
		"its own fault":     {outage: githubtest.Outage{Status: 500}, reason: "GitHub answered 500"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			at := domain.DeliveryTarget{Ref: "example-org/shop-web#90"}
			// Go's transport repeats a read whose reused connection broke, so the outage outlasts that.
			c.outage.N = 20
			r.fake.Break(c.outage)
			_, _, find := r.adapter.Find(context.Background(), at)
			_, post := r.adapter.Post(context.Background(), at, "x")
			edit := r.adapter.Edit(context.Background(), at, "1", "x")
			for verb, err := range map[string]error{"find": find, "post": post, "edit": edit} {
				got, ok := errors.AsType[*domain.SourceError](err)
				if !ok || got.Reason != c.reason || got.Down != c.down || got.After < c.atLeast || got.After > c.atMost {
					t.Errorf("%s: %+v, want %q", verb, got, c.reason)
				}
			}
		})
	}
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
