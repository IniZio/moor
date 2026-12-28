package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/IniZio/moor/internal/domain"
)

// errGitHub500 is GitHub answering 500 to a git call, with the URL and address the fault carries.
var errGitHub500 = fmt.Errorf("list the refs of https://x-access-token@10.1.2.3/example-org/shop-web.git: %w",
	plumbing.NewUnexpectedError(&githttp.Err{Response: &http.Response{
		StatusCode: http.StatusInternalServerError, Status: "500 Internal Server Error",
		Request: &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "https", Host: "10.1.2.3", Path: "/example-org/shop-web.git/info/refs"}},
	}, Reason: "/var/lib/moor/x"}))

func TestAReadSetGitHubFailedSaysItsStatusAndNoAddress(t *testing.T) {
	t.Parallel()
	head := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": ""}}
	submodules := newReadSets(stubForge{fail: errGitHub500}, nil, nil)
	covered := newReadSets(head, func(context.Context) ([]domain.Repo, error) { return nil, errGitHub500 }, nil)
	covered.specReads = func(context.Context, domain.SettingsRepo) ([]domain.Repo, error) { return []domain.Repo{shopWeb}, nil }
	for want, reads := range map[string]*readSets{
		"the submodules example-org/shop-web declares on its default branch could not be read from GitHub: GitHub answered 500": submodules,
		"the repositories the repo spec of example-org/shop-web reads could not be checked on GitHub: GitHub answered 500":      covered,
	} {
		_, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
		if refused, ok := err.(*domain.RefusedError); !ok || refused.Reason != want { //nolint:errorlint // For returns the refusal itself
			t.Errorf("the read set failed with %v, want the refusal %q", err, want)
		}
	}
}

func TestAHomeGitHubFailedToFetchSaysItsStatusAndNoAddress(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	r := newHomeRig(t)
	r.commit("main", teamSkills("alpha"))
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSkills(t, h, "alpha"))
	eventually(t, "the worker to rest", idle(h))
	r.commit("main", teamSkills("alpha", "beta"))
	r.git.Fail(2)
	h.Pushed(homeRepoName, "main")
	eventually(t, "the reason", func() bool { _, p := skillNames(t, h); return p != "" })
	_, problem := skillNames(t, h)
	lock := lockOn(t, a, h, a.startTask("Fix the checkout")).Unknown["home"]
	for site, got := range map[string]string{"the home's notice": problem, "the lock": lock} {
		if !strings.Contains(got, "GitHub answered 500") || strings.Contains(got, "://") || strings.Contains(got, "127.0.0.1") {
			t.Errorf("%s reads %q, want GitHub's status and no address", site, got)
		}
	}
}
