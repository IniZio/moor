package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

var exampleHome = domain.Repo{Host: "github.com", Path: "example-org/home"}

// armWithCopies seeds arm run 81 with two tasks that name shop-web and home, and arm run 86 with one. Arm 81 saved a
// pull request 7 in the copy of each repository, and arm 86 saved one in its copy of home only under another number.
func armWithCopies(t *testing.T, a *app) {
	t.Helper()
	a.seed(armOf("81", "81", true), armOf("82", "81", true), armOf("86", "86", true), seeded("87", 1, domain.Running, "Mia"))
	db, ctx := a.store(), context.Background()
	pull := func(n int, title string) domain.ShadowMade {
		return domain.ShadowMade{Pulls: []domain.ShadowPull{{
			Number: n, Title: title, Head: "deps/" + title, Base: "trunk", Body: "Body of " + title, Diff: "+++ b/" + title,
			Comments: []domain.ShadowNote{{ID: 1, Body: "Comment on " + title}},
			Reviews:  []domain.ShadowNote{{ID: 2, Body: "Review of " + title, State: "APPROVED"}},
		}}}
	}
	for _, c := range []struct {
		arm  domain.TaskID
		repo domain.Repo
		made domain.ShadowMade
	}{
		{"81", shopWeb, pull(7, "own-pin")}, {"81", exampleHome, pull(7, "home-pin")}, {"86", exampleHome, pull(9, "other-arm")},
	} {
		if _, err := db.SaveCopy(ctx, c.arm, c.repo, 0, domain.CopySaved{Made: c.made}); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	homePull = "/tasks/%s/shadow/example-org/home/pulls/7"
	ownPull  = "/tasks/%s/shadow/example-org/shop-web/pulls/7"
)

func pullOf(path, id string) string { return fmt.Sprintf(path, id) }

// The page of a pull request of the copy of a second repository shows that pull request, the copy of the address and
// not the task's own, and names the second repository. A task the arm started reaches it under its own id.
func TestAShadowPullPageOfASecondRepositoryShowsItsPullRequestAndNamesIt(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	armWithCopies(t, a)
	for _, id := range []string{"81", "82"} {
		r := a.do(get("Mia", pullOf(homePull, id)))
		r.has(t, http.StatusOK, "home-pin", "deps/home-pin", "trunk", "Body of home-pin", "Comment on home-pin", "Review of home-pin", "APPROVED",
			"+++ b/home-pin", "home-pin #7", "into trunk of example-org/home", `href="/tasks/`+id+`"`)
		r.lacks(t, "own-pin", "example-org/shop-web", "example-org/home#7")
		a.do(get("Mia", pullOf(ownPull, id))).has(t, http.StatusOK, "own-pin", "into trunk of example-org/shop-web")
	}
	// The address without a repository still means the task's own repository, and names none.
	own := a.do(get("Mia", "/tasks/82/shadow/pulls/7"))
	own.has(t, http.StatusOK, "own-pin", "deps/own-pin into trunk, on the Try")
	own.lacks(t, " of example-org/shop-web", "home-pin")
}

// A reader who sees the task's repository and not the second one gets the 404 of a page that is not there for the
// second one, and still the page of the task's own repository.
func TestAShadowPullPageOfASecondRepositoryIsNotFoundToAReaderWhoDoesNotSeeIt(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).withRepos().close()
	gh := githubtest.NewForTest(t)
	a, _ := ownSignInOn(t, dsn, gh)
	ana := githubtest.User{ID: 1003, Login: "Ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web", "example-org/home"}}
	byAna, byZed := signedIn(t, a, gh, ana), signedIn(t, a, gh, zed)
	armWithCopies(t, a)
	a.do(as(byAna, get("", pullOf(homePull, "82")))).has(t, http.StatusOK, "home-pin", "into trunk of example-org/home")
	a.do(as(byAna, get("", "/tasks/82/shadow/Example-Org/Home/pulls/7"))).has(t, http.StatusOK, "home-pin", "into trunk of example-org/home")
	a.do(as(byZed, get("", pullOf(homePull, "82")))).has(t, http.StatusNotFound)
	a.do(as(byZed, get("", "/tasks/82/shadow/Example-Org/Home/pulls/7"))).has(t, http.StatusNotFound)
	a.do(as(byZed, get("", pullOf(homePull, "81")))).has(t, http.StatusNotFound)
	a.do(as(byZed, get("", "/tasks/82/shadow/pulls/7"))).has(t, http.StatusOK, "own-pin")
	a.do(as(byZed, get("", pullOf(ownPull, "82")))).has(t, http.StatusOK, "own-pin")
}

func TestAShadowPullPageOfASecondRepositoryIsNotFoundWhereTheArmHoldsNoSuchPullRequest(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	armWithCopies(t, a)
	for name, path := range map[string]string{
		"an unknown repository":              "/tasks/81/shadow/example-org/nowhere/pulls/7",
		"a repository of another owner":      "/tasks/81/shadow/other-org/home/pulls/7",
		"an unknown number":                  "/tasks/81/shadow/example-org/home/pulls/8",
		"a number that is no number":         "/tasks/81/shadow/example-org/home/pulls/x",
		"a task with no arm":                 pullOf(homePull, "87"),
		"a task that does not exist":         pullOf(homePull, "99"),
		"a pull request of another arm":      "/tasks/86/shadow/example-org/home/pulls/7",
		"a pull request of another arm, own": "/tasks/86/shadow/example-org/shop-web/pulls/7",
	} {
		if got := a.do(get("Mia", path)); got.code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404: %s", name, got.code, got.body)
		}
	}
	a.do(get("Mia", "/tasks/86/shadow/example-org/home/pulls/9")).has(t, http.StatusOK, "other-arm")
}
