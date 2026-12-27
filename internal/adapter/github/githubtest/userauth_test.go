package githubtest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The user authorization below is GitHub's web application flow for a GitHub App, as its reference gives it
// (https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app):
// authorize takes client_id, redirect_uri (a callback URL listed in the app's settings, else the first one is used),
// state (given back as it came, for the app to compare), code_challenge and S256; the token exchange takes client_id,
// client_secret, code, redirect_uri and code_verifier, and answers access_token (ghu_), expires_in 28800, refresh_token
// (ghr_), refresh_token_expires_in 15897600, scope "" and token_type bearer. Errors of the exchange answer 200 with an
// error name: incorrect_client_credentials, redirect_uri_mismatch, bad_verification_code.

const (
	signInCallback  = "https://moor.example.com/signin/callback"
	connectCallback = "https://moor.example.com/connect/github/callback"
	verifier        = "a-long-random-verifier-of-at-least-43-characters-ok"
)

var kai = User{ID: 1234, Login: "kai", Name: "Kai Example"}

func challengeOf(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorized is a fake with the app's two callbacks and kai to approve.
func authorized(t *testing.T) *Fake {
	t.Helper()
	f := NewForTest(t)
	f.SetCallback(signInCallback)
	f.AddCallback(connectCallback)
	f.AddUser(kai)
	return f
}

// authorizeAt opens the authorize address the way a browser does and does not follow where it is sent.
func authorizeAt(t *testing.T, f *Fake, q url.Values) *http.Response {
	t.Helper()
	if !q.Has("client_id") {
		q.Set("client_id", ClientID)
	}
	if !q.Has("code_challenge") {
		q.Set("code_challenge", challengeOf(verifier))
		q.Set("code_challenge_method", "S256")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(f.URL() + "/login/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// approved is the callback address the browser is sent to, which names the code and the state.
func approved(t *testing.T, resp *http.Response) *url.URL {
	t.Helper()
	to, err := resp.Location()
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize answers %d with no way on: %v", resp.StatusCode, err)
	}
	return to
}

// exchange posts to the token endpoint as the app's server does and reads the answer.
func exchange(t *testing.T, f *Fake, form url.Values) map[string]any {
	t.Helper()
	for k, v := range map[string]string{"client_id": ClientID, "client_secret": ClientSecret, "grant_type": "authorization_code", "code_verifier": verifier} {
		if !form.Has(k) {
			form.Set(k, v)
		}
	}
	resp, err := http.PostForm(f.URL()+"/login/oauth/access_token", form)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the token endpoint answered %d %q", resp.StatusCode, raw)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the token endpoint answered %d %v, GitHub answers 200 with the error", resp.StatusCode, doc)
	}
	return doc
}

func whoIs(t *testing.T, f *Fake, token string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, f.URL()+"/user", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var doc map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&doc)
	return resp.StatusCode, doc
}

func TestAuthorizeSendsTheCodeAndTheStateBackToTheCallbackTheRequestNames(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	state := "a b&c=d/é?#"
	cases := []struct {
		name, redirect, want string
	}{
		{"a callback the app lists second", connectCallback, connectCallback},
		{"the callback the app lists first", signInCallback, signInCallback},
		{"none, so the first one listed", "", signInCallback},
	}
	for _, c := range cases {
		q := url.Values{"state": {state}}
		if c.redirect != "" {
			q.Set("redirect_uri", c.redirect)
		}
		to := approved(t, authorizeAt(t, f, q))
		if got := to.Scheme + "://" + to.Host + to.Path; got != c.want {
			t.Errorf("%s: sent to %s, want %s", c.name, got, c.want)
		}
		if to.Query().Get("state") != state || to.Query().Get("code") == "" || to.Query().Has("error") {
			t.Errorf("%s: sent back %v, want the state exactly as it came and a code", c.name, to.Query())
		}
	}
}

func TestAuthorizeDoesNotSendAnyoneToACallbackTheAppDoesNotList(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	for _, to := range []string{"https://evil.example/cb", connectCallback + "?next=/x", signInCallback + "/more", "http://moor.example.com/signin/callback"} {
		resp := authorizeAt(t, f, url.Values{"state": {"s"}, "redirect_uri": {to}})
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" {
			t.Errorf("redirect_uri %s: answered %d to %q, want a refusal that sends nowhere", to, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestTheTokenIsTheApprovingUsersAndItsAnswerHasTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	lee := User{ID: 2002, Login: "lee", Name: "Lee Example"}
	f.AddUser(lee)
	for _, who := range []User{kai, lee} {
		f.SignInAs(who)
		code := approved(t, authorizeAt(t, f, url.Values{"state": {"s"}, "redirect_uri": {connectCallback}})).Query().Get("code")
		doc := exchange(t, f, url.Values{"code": {code}, "redirect_uri": {connectCallback}})
		token, _ := doc["access_token"].(string)
		refresh, _ := doc["refresh_token"].(string)
		if !strings.HasPrefix(token, "ghu_") || !strings.HasPrefix(refresh, "ghr_") || doc["token_type"] != "bearer" || doc["scope"] != "" ||
			doc["expires_in"] != float64(28800) || doc["refresh_token_expires_in"] != float64(15897600) {
			t.Fatalf("%s: the exchange answered %v, want GitHub's documented answer", who.Login, doc)
		}
		status, me := whoIs(t, f, token)
		if status != http.StatusOK || me["login"] != who.Login || me["id"] != float64(who.ID) {
			t.Errorf("%s: GET /user answered %d %v, want the approving user", who.Login, status, me)
		}
	}
	if status, _ := whoIs(t, f, "ghu_never_given"); status != http.StatusUnauthorized {
		t.Errorf("GET /user with a token never given answered %d, want 401", status)
	}
}

func TestACodeIsExchangedOnceAndOnlyForTheAppsOwnClient(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	code := func() string {
		return approved(t, authorizeAt(t, f, url.Values{"state": {"s"}, "redirect_uri": {connectCallback}})).Query().Get("code")
	}
	good := code()
	if doc := exchange(t, f, url.Values{"code": {good}, "redirect_uri": {connectCallback}}); doc["access_token"] == nil {
		t.Fatalf("the first exchange answered %v", doc)
	}
	refused := []struct {
		name string
		form url.Values
		want string
	}{
		{"the same code again", url.Values{"code": {good}}, "bad_verification_code"},
		{"a code never given", url.Values{"code": {"code-999"}}, "bad_verification_code"},
		{"the wrong secret", url.Values{"code": {code()}, "client_secret": {"not-the-secret"}}, "incorrect_client_credentials"},
		{"the wrong client", url.Values{"code": {code()}, "client_id": {"Iv1.another"}}, "incorrect_client_credentials"},
		{"the wrong verifier", url.Values{"code": {code()}, "code_verifier": {"another-verifier-of-at-least-43-characters-long"}}, "bad_verification_code"},
		{"a callback the app does not list", url.Values{"code": {code()}, "redirect_uri": {"https://evil.example/cb"}}, "redirect_uri_mismatch"},
	}
	for _, c := range refused {
		if doc := exchange(t, f, c.form); doc["error"] != c.want || doc["access_token"] != nil {
			t.Errorf("%s: answered %v, want the error %s and no token", c.name, doc, c.want)
		}
	}
}

func TestADeniedAuthorizeComesBackWithAccessDeniedAndTheStateAndNoCode(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	f.DenyNext()
	to := approved(t, authorizeAt(t, f, url.Values{"state": {"the-state"}, "redirect_uri": {connectCallback}}))
	q := to.Query()
	if to.Scheme+"://"+to.Host+to.Path != connectCallback || q.Get("error") != "access_denied" || q.Get("state") != "the-state" || q.Has("code") || q.Get("error_description") == "" {
		t.Errorf("a denied authorize went to %s, want %s with error=access_denied, the state and no code", to, connectCallback)
	}
	if again := approved(t, authorizeAt(t, f, url.Values{"state": {"s"}})).Query(); again.Get("code") == "" || again.Has("error") {
		t.Errorf("the authorize after the denial went to %v, want a code: a denial is for one authorize", again)
	}
}

func TestThePageWherePeopleChooseKeepsTheCallbackTheAuthorizeNamed(t *testing.T) {
	t.Parallel()
	f := authorized(t)
	f.AskConsent()
	q := url.Values{"state": {"the-state"}, "redirect_uri": {connectCallback}, "client_id": {ClientID}, "code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}}
	page, err := http.Get(f.URL() + "/login/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	if page.StatusCode != http.StatusOK || !strings.Contains(string(raw), `name="redirect_uri" value="`+connectCallback+`"`) {
		t.Fatalf("the page answered %d %s, want one that carries the redirect_uri on", page.StatusCode, raw)
	}
	q.Set("login", "kai")
	q.Set("decision", "authorize")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.PostForm(f.URL()+"/login/oauth/authorize", q)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	to := approved(t, resp)
	if to.Scheme+"://"+to.Host+to.Path != connectCallback || to.Query().Get("state") != "the-state" || to.Query().Get("code") == "" {
		t.Errorf("authorizing on the page went to %s, want %s with the state and a code", to, connectCallback)
	}
}
