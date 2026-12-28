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
	"strings"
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
	if resp, message := answerOf(err); resp != nil {
		e := &domain.SourceError{Reason: fmt.Sprintf("GitHub answered %d", resp.StatusCode), Err: err}
		switch resp.StatusCode {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			e.Down, e.After = true, retryAfter(resp.Header.Get("Retry-After"), time.Now())
		default:
			if message != "" && resp.StatusCode < http.StatusInternalServerError {
				e.Reason += ", " + message
			}
		}
		return e
	}
	if brokeOff(err) {
		return &domain.SourceError{Reason: "the connection to GitHub broke off", Down: true, Err: err}
	}
	return err
}

// Answered is the HTTP status GitHub answered a failed call with, through its API or git, when it answered one.
func Answered(err error) (int, bool) {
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

// Unreached words a failed call to GitHub for a page or a stored row: the status GitHub answered, else that moor could
// not reach it. It carries no URL, address or git text.
func Unreached(err error) string {
	if status, ok := Answered(err); ok {
		return fmt.Sprintf("GitHub answered %d", status)
	}
	return "moor could not reach GitHub"
}

func answerOf(err error) (*http.Response, string) {
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok {
		return e.Response, e.Message
	}
	if e, ok := errors.AsType[*ghinstallation.HTTPError](err); ok {
		return e.Response, ""
	}
	if e, ok := errors.AsType[*plumbing.UnexpectedError](err); ok {
		if h, ok := errors.AsType[*githttp.Err](e.Err); ok {
			return h.Response, strings.TrimSpace(h.Reason)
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
