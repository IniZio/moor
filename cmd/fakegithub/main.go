// Command fakegithub runs the fake GitHub that the tests use as a process, so a portal can be driven by hand against
// it. It serves the endpoints the GitHub adapter calls and keeps its comments, which GET /_fake/comments lists, and the
// installation tokens it was asked for, which GET /_fake/tokens lists. It makes a throwaway App key in a folder, is
// installed on the pull request's repository and those -installed names, serves the .gitmodules that -submodule
// declares on a repository's default branch, and never reaches the real API. With -user it also signs people in: an
// authorize page (which takes any of the repeatable -callback-url as its redirect_uri), a device flow the first -user approves at its second poll, expiring tokens, GET /_fake/signin for the refreshes and revokes, and POST /_fake/deauthorize.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

// defaultHead is the head of the default branch of each repository given a -submodule.
const defaultHead = "0d5e7a1b2c3d4e5f60718293a4b5c6d7e8f90a1b"

func main() {
	keyDir := flag.String("key-dir", "", "folder to write the throwaway App key in")
	repo := flag.String("repo", "example-org/shop-web", "repository of the pull request the fake serves")
	number := flag.Int("number", 90, "number of the pull request")
	title := flag.String("title", "Add search to the shop", "title of the pull request")
	author := flag.String("author", "ana", "author of the pull request")
	sha := flag.String("sha", "5f0e2b19c4d7", "head commit of the pull request")
	repoTokens := map[string]string{}
	pairFlag("repo-token", "name=token", "the token a token limited to that one repository gets", func(name, token string) { repoTokens[name] = token })
	installed := listFlag("installed", "another repository the App is installed on")
	appSlug := flag.String("app-slug", "", "the App's public name, which its install page is named by; empty for none")
	private := listFlag("private", "a repository a read with no token finds not found")
	modules := map[string]string{}
	pairFlag("submodule", "owner/name=url", "a submodule the repository's default branch declares", func(repo, url string) {
		modules[repo] += fmt.Sprintf("[submodule %q]\n\turl = %s\n", url, url)
	})
	heads := map[string]string{}
	pairFlag("head", "owner/name=commit", "the head of the repository's default branch", func(repo, sha string) { heads[repo] = sha })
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
	markRepos(f, repoTokens, *private)
	owner, _, _ := strings.Cut(*repo, "/")
	f.AddInstallation(owner, false, append([]string{*repo}, slices.DeleteFunc(*installed, func(r string) bool { return r == *repo })...)...)
	setRepos(f, modules, heads, *appSlug)
	signIn(f)
	f.AddPullRequest(githubtest.PullRequest{Repo: *repo, Number: *number, Title: *title, Author: *author, SHA: *sha, Branch: "search"})
	fmt.Printf("url=%s\nkey=%s\n", f.URL(), key)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
}

// pairFlag binds the repeatable flag name, whose values read form, a key=value pair, and gives each pair to set.
func pairFlag(name, form, usage string, set func(key, value string)) {
	flag.Func(name, form+": "+usage+", repeatable", func(s string) error {
		key, value, ok := strings.Cut(s, "=")
		if !ok || key == "" || value == "" {
			return fmt.Errorf("%q is not %s", s, form)
		}
		set(key, value)
		return nil
	})
}

// signInFlags binds the sign-in flags and gives what applies them once parsed; without -user nobody signs in.
func signInFlags() func(*githubtest.Fake) {
	var users []githubtest.User
	flag.Func("user", "id:login:name:repo,repo: a person the authorize page offers, the first chosen by default, repeatable; a repo ending in :read is read only", func(s string) error {
		u, err := parseUser(s)
		users = append(users, u)
		return err
	})
	var callbacks []string
	flag.Func("callback-url", "URL: a callback URL the app lists, where the authorize page sends people back; an authorize names one as its redirect_uri, else the first is used, repeatable", func(s string) error {
		callbacks = append(callbacks, s)
		return nil
	})
	accessLife := flag.Duration("access-life", 8*time.Hour, "how long an access token lasts")
	refreshLife := flag.Duration("refresh-life", 15897600*time.Second, "how long a refresh token lasts")
	return func(f *githubtest.Fake) {
		if len(users) == 0 {
			return
		}
		f.AskConsent()
		f.SetTokenLives(*accessLife, *refreshLife)
		for i, u := range callbacks {
			if i == 0 {
				f.SetCallback(u)
			} else {
				f.AddCallback(u)
			}
		}
		for _, u := range users {
			f.AddUser(u)
		}
	}
}

// parseUser reads id:login:name:repo,repo, where the repositories may be empty and one ending in :read is read only.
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
		u.Repositories, u.ReadOnly = splitRepos(parts[3])
	}
	return u, nil
}

func splitRepos(list string) (push, read []string) {
	for _, repo := range strings.Split(list, ",") {
		if name, ok := strings.CutSuffix(repo, ":read"); ok {
			read = append(read, name)
		} else {
			push = append(push, repo)
		}
	}
	return push, read
}

// listFlag is a repeatable owner/name flag.
func listFlag(name, usage string) *[]string {
	var out []string
	flag.Func(name, "owner/name: "+usage+", repeatable", func(s string) error {
		out = append(out, s)
		return nil
	})
	return &out
}

// markRepos gives each repository in tokens its own token and makes each in private private.
func markRepos(f *githubtest.Fake, tokens map[string]string, private []string) {
	for name, token := range tokens {
		f.SetRepoToken(name, token)
	}
	for _, name := range private {
		f.SetPrivate(name)
	}
}

// setRepos gives each repository its .gitmodules and default branch head, and the App its public name when one is given.
func setRepos(f *githubtest.Fake, modules, heads map[string]string, appSlug string) {
	for name, text := range modules {
		f.SetTree(name, githubtest.Tree{Commit: defaultHead})
		f.SetFile(name, defaultHead, ".gitmodules", text)
	}
	for name, sha := range heads {
		f.SetTree(name, githubtest.Tree{Commit: sha})
	}
	if appSlug != "" {
		f.SetApp(appSlug, appSlug)
	}
}
