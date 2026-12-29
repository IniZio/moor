package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// sourceError says in plain words how GitHub failed a call, and whether the same call may work later. An error that is
// not GitHub's, or that the caller's own ctx ended, stays as it is.
func sourceError(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	if wait, ok := rateLimited(err, time.Now()); ok {
		return &domain.SourceError{Reason: limitWords(wait), Down: wait > 0, After: wait, Err: err}
	}
	if resp, message := answerOf(err); resp != nil {
		e := &domain.SourceError{Reason: answerWords(resp.StatusCode, message), Err: err}
		switch resp.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			e.Down, e.After = true, retryAfter(resp.Header.Get("Retry-After"), time.Now())
		}
		return e
	}
	if brokeOff(err) {
		return &domain.SourceError{Reason: "the connection to GitHub broke off", Down: true, Err: err}
	}
	return err
}

// Said is what GitHub answered a failed call with, through its API or git, in a person's words: that it rate-limited
// moor and how long it asked moor to wait, or else its status and, from its API below 500, its message. It is false when
// GitHub answered nothing. It carries no URL, address or git text.
func Said(err error) (string, bool) {
	if wait, ok := rateLimited(err, time.Now()); ok {
		return limitWords(wait), true
	}
	if resp, message := answerOf(err); resp != nil {
		return answerWords(resp.StatusCode, message), true
	}
	if status, ok := statusOf(err); ok {
		return answerWords(status, ""), true
	}
	return "", false
}

// statusOf is the status GitHub answered a failed call with, through its API or git, false when it answered nothing.
func statusOf(err error) (int, bool) {
	if resp, _ := answerOf(err); resp != nil {
		return resp.StatusCode, true
	}
	for status, sentinel := range map[int]error{
		http.StatusUnauthorized: transport.ErrAuthenticationRequired,
		http.StatusForbidden:    transport.ErrAuthorizationFailed,
		http.StatusNotFound:     transport.ErrRepositoryNotFound,
	} {
		if errors.Is(err, sentinel) {
			return status, true
		}
	}
	return 0, false
}

// Unreached words a failed call to GitHub for a page or a stored row: what GitHub answered, else that moor could not
// reach it.
func Unreached(err error) string {
	if words, ok := Said(err); ok {
		return words
	}
	return "moor could not reach GitHub"
}

func answerWords(status int, message string) string {
	words := fmt.Sprintf("GitHub answered %d", status)
	if message != "" && status < http.StatusInternalServerError {
		words += ", " + message
	}
	return words
}

// rateLimited is the wait GitHub asked for when it refused a call for moor's rate limit, primary or secondary.
func rateLimited(err error, now time.Time) (time.Duration, bool) {
	if e, ok := errors.AsType[*github.RateLimitError](err); ok {
		return max(e.Rate.Reset.Sub(now), 0), true
	}
	if e, ok := errors.AsType[*github.AbuseRateLimitError](err); ok {
		if e.RetryAfter != nil {
			return max(*e.RetryAfter, 0), true
		}
		return limitWait(e.Response, now), true
	}
	resp, _ := answerOf(err)
	if resp == nil {
		return 0, false
	}
	limited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0"))
	return limitWait(resp, now), limited
}

// limitWait reads the wait of a rate limit from its Retry-After, or else from the time its limit resets.
func limitWait(resp *http.Response, now time.Time) time.Duration {
	if resp == nil {
		return 0
	}
	if header := resp.Header.Get("Retry-After"); header != "" {
		return retryAfter(header, now)
	}
	if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		return max(time.Unix(reset, 0).Sub(now), 0)
	}
	return 0
}

// limitWords says GitHub rate-limited moor, and how long it asked moor to wait when it said.
func limitWords(wait time.Duration) string {
	if wait <= 0 {
		return "GitHub rate-limited moor"
	}
	return "GitHub rate-limited moor and asked it to wait " + span(wait)
}

// span is a wait in whole seconds under two minutes, else in whole minutes, rounded up.
func span(d time.Duration) string {
	n, unit := int((d+time.Second-1)/time.Second), "second"
	if d >= 2*time.Minute {
		n, unit = int((d+time.Minute-1)/time.Minute), "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return strconv.Itoa(n) + " " + unit
}

// answerOf is the answer GitHub gave a failed call, and the message of its API. The reason of a git answer is the
// host's text and is left out.
func answerOf(err error) (*http.Response, string) {
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok {
		return e.Response, e.Message
	}
	if e, ok := errors.AsType[*ghinstallation.HTTPError](err); ok {
		return e.Response, ""
	}
	if e, ok := errors.AsType[*plumbing.UnexpectedError](err); ok {
		if h, ok := errors.AsType[*githttp.Err](e.Err); ok {
			return h.Response, ""
		}
	}
	return nil, ""
}

func brokeOff(err error) bool {
	_, call := errors.AsType[*url.Error](err)
	_, conn := errors.AsType[net.Error](err)
	return call || conn || errors.Is(err, io.ErrUnexpectedEOF)
}

// retryAfter reads a Retry-After header, which is seconds or a date, as the time from now.
func retryAfter(header string, now time.Time) time.Duration {
	if n, err := strconv.Atoi(header); err == nil {
		return max(time.Duration(n)*time.Second, 0)
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0)
	}
	return 0
}
