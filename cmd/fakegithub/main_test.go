package main

import (
	"flag"
	"net/http"
	"net/url"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

// The App lists a callback for sign-in and another for Connect, so a portal run against this process can do both.
func TestTheCallbackURLFlagRepeatsAndAnAuthorizeMayNameAnyOfThem(t *testing.T) {
	signIn, connect := "http://portal.test/signin/callback", "http://portal.test/connect/github/callback"
	apply := signInFlags()
	if err := flag.CommandLine.Parse([]string{"-user", "1234:kai:Kai Example", "-callback-url", signIn, "-callback-url", connect}); err != nil {
		t.Fatal(err)
	}
	f := githubtest.NewForTest(t)
	apply(f)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for name, c := range map[string]struct{ redirect, want string }{"the second": {connect, connect}, "the first": {signIn, signIn}, "none": {"", signIn}} {
		q := url.Values{"client_id": {githubtest.ClientID}, "code_challenge": {"c"}, "code_challenge_method": {"S256"}, "state": {"s"}}
		if c.redirect != "" {
			q.Set("redirect_uri", c.redirect)
		}
		// The fake asks who is signing in, as its page does for -user; the person chosen authorizes.
		form := q
		form.Set("login", "kai")
		form.Set("decision", "authorize")
		resp, err := client.PostForm(f.URL()+"/login/oauth/authorize", form)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		to, err := resp.Location()
		if err != nil || to.Scheme+"://"+to.Host+to.Path != c.want {
			t.Errorf("%s: sent to %v (%v), want %s", name, to, err, c.want)
		}
	}
}
