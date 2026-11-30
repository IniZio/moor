// Command fakegithub runs the fake GitHub that the tests use as a process, so a portal can be driven by hand against
// it. It serves the endpoints the GitHub adapter calls and keeps its comments, which GET /_fake/comments lists, and the
// installation tokens it was asked for, which GET /_fake/tokens lists. With -user it also signs people in: an
// authorize page, expiring tokens, GET /_fake/signin for the refreshes and revokes, and POST /_fake/deauthorize.
// It makes a throwaway App key in a folder and never reaches the real API.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

func main() {
	keyDir := flag.String("key-dir", "", "folder to write the throwaway App key in")
	repo := flag.String("repo", "example-org/shop-web", "repository of the pull request the fake serves")
	number := flag.Int("number", 90, "number of the pull request")
	title := flag.String("title", "Add search to the shop", "title of the pull request")
	author := flag.String("author", "ana", "author of the pull request")
	sha := flag.String("sha", "5f0e2b19c4d7", "head commit of the pull request")
	repoTokens := map[string]string{}
	flag.Func("repo-token", "name=token: the token a token limited to that one repository gets, repeatable", func(s string) error {
		name, token, ok := strings.Cut(s, "=")
		if !ok || name == "" || token == "" {
			return fmt.Errorf("%q is not name=token", s)
		}
		repoTokens[name] = token
		return nil
	})
	signIn := signInFlags()
	flag.Parse()
	if *keyDir == "" {
		fmt.Fprintln(os.Stderr, "fakegithub: -key-dir is required")
		os.Exit(2)
	}
	key, err := githubtest.WriteKey(*keyDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakegithub:", err)
		os.Exit(1)
	}
	f := githubtest.New()
	defer f.Close()
	for name, token := range repoTokens {
		f.SetRepoToken(name, token)
	}
	signIn(f)
	f.AddPullRequest(githubtest.PullRequest{Repo: *repo, Number: *number, Title: *title, Author: *author, SHA: *sha, Branch: "search"})
	fmt.Printf("url=%s\nkey=%s\n", f.URL(), key)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
}

// signInFlags binds the sign-in flags and gives what applies them once parsed; without -user nobody signs in.
func signInFlags() func(*githubtest.Fake) {
	var users []githubtest.User
	flag.Func("user", "id:login:name:repo,repo: a person the authorize page offers, the first chosen by default, repeatable", func(s string) error {
		u, err := parseUser(s)
		users = append(users, u)
		return err
	})
	callback := flag.String("callback-url", "", "the app's callback URL, where the authorize page sends people back")
	accessLife := flag.Duration("access-life", 8*time.Hour, "how long an access token lasts")
	refreshLife := flag.Duration("refresh-life", 15897600*time.Second, "how long a refresh token lasts")
	return func(f *githubtest.Fake) {
		if len(users) == 0 {
			return
		}
		f.AskConsent()
		f.SetTokenLives(*accessLife, *refreshLife)
		if *callback != "" {
			f.SetCallback(*callback)
		}
		for _, u := range users {
			f.AddUser(u)
		}
	}
}

// parseUser reads id:login:name:repo,repo, where the repositories may be empty.
func parseUser(s string) (githubtest.User, error) {
	parts := strings.SplitN(s, ":", 4)
	if len(parts) < 3 {
		return githubtest.User{}, fmt.Errorf("%q is not id:login:name:repo,repo", s)
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || parts[1] == "" {
		return githubtest.User{}, fmt.Errorf("%q needs a number id and a login", s)
	}
	u := githubtest.User{ID: id, Login: parts[1], Name: parts[2]}
	if len(parts) == 4 && parts[3] != "" {
		u.Repositories = strings.Split(parts[3], ",")
	}
	return u, nil
}
