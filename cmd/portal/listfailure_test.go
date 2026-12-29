package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
)

const (
	listSignIn       = "GitHub refused the sign-in of the GitHub App. Check its App id and private key in Connections"
	listPermission   = "GitHub refused the GitHub App permission to list repositories. An organisation owner can grant it in the settings of the App on GitHub"
	listNotInstalled = "GitHub says the GitHub App is no longer installed on an account it listed. An organisation owner can install it again"
	listUnreached    = "moor could not reach GitHub. moor fetches the list again by itself"
	listOther        = "moor could not get the list of repositories from GitHub. moor fetches it again by itself"
	listAgain        = ". moor fetches the list again by itself"
)

// listWords is what each fault of gitHubFaults reads as when it failed the list.
var listWords = map[string]string{
	"401":                                 listSignIn,
	"403":                                 listPermission,
	"404":                                 listNotInstalled,
	"422":                                 listOther,
	"a primary rate limit":                "GitHub rate-limited moor and asked it to wait 12 minutes" + listAgain,
	"a primary rate limit past its reset": "GitHub rate-limited moor" + listAgain,
	"a secondary rate limit":              "GitHub rate-limited moor and asked it to wait 42 seconds" + listAgain,
	"a secondary rate limit by git":       "GitHub rate-limited moor and asked it to wait 30 seconds" + listAgain,
	"500":                                 listOther,
	"503":                                 listUnreached,
	"a dial error":                        listUnreached,
	"a context deadline":                  listUnreached,
	"a git fault with a status":           listOther,
	"a git refusal with a status":         listPermission,
	"a git fault without a status":        listOther,
}

func TestEveryGitHubFaultFailsTheRepositoryListInFixedWords(t *testing.T) {
	t.Parallel()
	for name, c := range gitHubFaults() {
		want, ok := listWords[name]
		if !ok {
			t.Errorf("%s has no words for a failed list", name)
			continue
		}
		if got := github.ListFailure(c.err); got != want {
			t.Errorf("%s fails the list as %q, want %q", name, got, want)
		}
	}
}

func TestAFailedListReadsInFixedWordsWhereverItShows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status  int
		message string
		words   string
	}{
		"bad credentials": {http.StatusUnauthorized, "Bad credentials", listSignIn},
		"no permission":   {http.StatusForbidden, "Resource not accessible by integration", listPermission},
		"not installed":   {http.StatusNotFound, "Integration not found", listNotInstalled},
		"rate limited":    {http.StatusTooManyRequests, "API rate limit exceeded for installation ID 1", "GitHub rate-limited moor and asked it to wait 60 minutes" + listAgain},
		"failed":          {http.StatusInternalServerError, "Server Error at 10.1.2.3", listOther},
		"down":            {http.StatusServiceUnavailable, "No server is currently available", listUnreached},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHookRig(t, defaultHome())
			r.fake.FailListing(c.status, c.message)
			note := "There is no repository list yet: " + c.words + "."
			for outlet, got := range map[string]reply{
				"the task box": r.do(get("Mia", "/tasks")),
				"Repositories": r.do(get("Mia", "/repositories")),
				"a start":      r.do(startJSON("Mia", "example-org/shop-web", "go")),
				"the Add list": r.do(get("Mia", "/api/repositories/addable")),
			} {
				if !strings.Contains(got.body, note) || strings.Contains(got.body, c.message) {
					t.Errorf("%s reads %q, want %q and not GitHub's %q", outlet, got.body, note, c.message)
				}
			}
		})
	}
}
