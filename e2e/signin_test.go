package e2e

import (
	"crypto/tls"
	"crypto/x509"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// The sign-in end to end: the portal and the fake GitHub as processes, the portal behind TLS, as the __Host- cookie
// needs, and a client that keeps cookies and follows redirects as a browser does.

const (
	miaUser = "1001:mia:Mia Example:example-org/shop-web"
	zedUser = "2002:zed:Zed Example:"
	// shortLife ends 3 seconds after the portal's 5-minute refresh lead starts, so a test sees one refresh soon.
	shortLife        = "5m3s"
	fakeClientID     = "Iv1.fakeclient"
	fakeClientSecret = "fake-client-secret"
)

type signInRig struct {
	url, fake, key string
	roots          *x509.CertPool
}

// startSignIn runs startSignInAlone beside the Docker tests, whose network changes make an open Chrome drop its requests.
func startSignIn(t *testing.T, mode string, fakeArgs ...string) *signInRig {
	t.Helper()
	t.Parallel()
	return startSignInAlone(t, mode, fakeArgs...)
}

// startSignInAlone runs the fake GitHub with Mia and Zed, then the portal with the sign-in mode behind a TLS front.
func startSignInAlone(t *testing.T, mode string, fakeArgs ...string) *signInRig {
	t.Helper()
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	front, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	rig := &signInRig{url: "https://" + front.Addr().String()}
	args := append([]string{"-user", miaUser, "-user", zedUser, "-callback-url", rig.url + "/signin/callback"}, fakeArgs...)
	rig.fake, rig.key = fakeGitHub(t, dir, args...)
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: dsn, env: []string{
		"PORTAL_SIGN_IN=" + mode, "PORTAL_GITHUB_URL=" + rig.fake, "PORTAL_GITHUB_API_URL=" + rig.fake,
		"PORTAL_GITHUB_CLIENT_ID=" + fakeClientID, "PORTAL_GITHUB_CLIENT_SECRET=" + fakeClientSecret,
	}}
	pt.start(t)
	caPEM, cert := rigCert(t, []string{"localhost"}, []net.IP{net.IPv4(127, 0, 0, 1)})
	rig.roots = x509.NewCertPool()
	rig.roots.AppendCertsFromPEM(caPEM)
	target, _ := url.Parse("http://" + pt.addr)
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.SetXForwarded()
	}}
	srv := &http.Server{
		Handler: proxy, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
	}
	go func() { _ = srv.ServeTLS(front, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return rig
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// visitor is a browser: it keeps cookies, follows redirects and trusts the test's CA.
type visitor struct {
	t   *testing.T
	rig *signInRig
	c   *http.Client
}

func (rig *signInRig) visitor(t *testing.T) *visitor {
	jar, err := cookiejar.New(nil)
	must(t, err)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: rig.roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(tr.CloseIdleConnections)
	return &visitor{t: t, rig: rig, c: &http.Client{Jar: jar, Transport: tr}}
}

type seen struct {
	status int
	body   string
	at     *url.URL
}

func (v *visitor) send(method, target string, form url.Values, headers ...string) seen {
	v.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	if strings.HasPrefix(target, "/") {
		target = v.rig.url + target
	}
	req, err := http.NewRequest(method, target, body)
	must(v.t, err)
	req.Header.Set("Accept", "text/html")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := v.c.Do(req)
	must(v.t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return seen{resp.StatusCode, string(b), resp.Request.URL}
}

func (v *visitor) get(target string, headers ...string) seen {
	v.t.Helper()
	return v.send(http.MethodGet, target, nil, headers...)
}

var (
	startLink = regexp.MustCompile(`href="(/signin/start[^"]*)"`)
	hidden    = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
)

// toForge visits page signed out, follows its sign-in action and gives the forge's authorize page.
func (v *visitor) toForge(page string) seen {
	v.t.Helper()
	out := v.get(page)
	m := startLink.FindStringSubmatch(out.body)
	if out.status != http.StatusUnauthorized || m == nil {
		v.t.Fatalf("signed out, %s answered %d: %s", page, out.status, out.body)
	}
	at := v.get(html.UnescapeString(m[1]))
	if at.at.String()[:len(v.rig.fake)] != v.rig.fake || !strings.Contains(at.body, ">Authorize</button>") {
		v.t.Fatalf("the sign-in action led to %s: %d %s", at.at, at.status, at.body)
	}
	return at
}

// answer submits the forge's authorize page as login, pressing Authorize or Cancel.
func (v *visitor) answer(at seen, login, decision string) seen {
	v.t.Helper()
	form := url.Values{"login": {login}, "decision": {decision}}
	for _, m := range hidden.FindAllStringSubmatch(at.body, -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	return v.send(http.MethodPost, v.rig.fake+"/login/oauth/authorize", form)
}

func (v *visitor) signIn(login string) seen {
	v.t.Helper()
	return v.answer(v.toForge("/tasks"), login, "authorize")
}

func (v *visitor) hasSession() bool {
	u, _ := url.Parse(v.rig.url)
	for _, c := range v.c.Jar.Cookies(u) {
		if c.Name == "__Host-moor_session" {
			return true
		}
	}
	return false
}

// me reads GET /api/me as an API caller does, with no text/html in Accept.
func (v *visitor) me(headers ...string) (int, string) {
	v.t.Helper()
	out := v.get("/api/me", append([]string{"Accept", "application/json"}, headers...)...)
	return out.status, out.body
}

func (rig *signInRig) forge(t *testing.T) (refreshes, revoked int) {
	t.Helper()
	var got struct {
		Refreshes int
		Revoked   []string
	}
	getJSON(t, rig.fake+"/_fake/signin", &got)
	return got.Refreshes, len(got.Revoked)
}

const signInAction = "Sign in with GitHub"

func TestAPersonSignsInAtTheForgeAndLandsOnTheTasksPage(t *testing.T) {
	rig := startSignIn(t, "github")
	v := rig.visitor(t)
	done := v.answer(v.toForge("/tasks?state=failed"), "mia", "authorize")
	if done.status != http.StatusOK || done.at.String() != rig.url+"/tasks?state=failed" {
		t.Fatalf("after authorizing: %d at %s", done.status, done.at)
	}
	if !strings.Contains(done.body, `aria-label="mia"`) || !strings.Contains(done.body, "@mia on GitHub") || !strings.Contains(done.body, "Sign out") {
		t.Fatalf("the Tasks page does not show mia signed in: %s", done.body)
	}
	if code, body := v.me(); code != http.StatusOK || !strings.Contains(body, `"id":"1001"`) || !strings.Contains(body, `"login":"mia"`) {
		t.Fatalf("/api/me: %d %s", code, body)
	}
}

func TestCancellingAtTheForgeComesBackToTheSignInPageWithASentence(t *testing.T) {
	rig := startSignIn(t, "github")
	v := rig.visitor(t)
	back := v.answer(v.toForge("/tasks"), "mia", "cancel")
	if back.status != http.StatusBadRequest || !strings.Contains(back.body, "Sign-in did not finish. Start it again.") ||
		!strings.Contains(back.body, signInAction) || v.hasSession() {
		t.Fatalf("after cancelling: %d at %s: %s", back.status, back.at, back.body)
	}
}

func TestAPersonWithNoRepositoryIsRefusedWithoutASession(t *testing.T) {
	rig := startSignIn(t, "github")
	v := rig.visitor(t)
	back := v.signIn("zed")
	if back.status != http.StatusForbidden || !strings.Contains(back.body, "You have no access to a repository moor is installed on. Ask an organisation owner to add the moor app to one of yours.") || v.hasSession() {
		t.Fatalf("zed got %d: %s", back.status, back.body)
	}
	if code, _ := v.me(); code != http.StatusUnauthorized {
		t.Fatalf("zed is signed in: %d", code)
	}
}

func TestSigningOutEndsTheSessionAndRevokesTheToken(t *testing.T) {
	rig := startSignIn(t, "github")
	v := rig.visitor(t)
	v.signIn("mia")
	out := v.send(http.MethodPost, "/signout", url.Values{})
	if out.status != http.StatusUnauthorized || !strings.Contains(out.body, signInAction) || v.hasSession() {
		t.Fatalf("after signing out: %d at %s: %s", out.status, out.at, out.body)
	}
	if code, _ := v.me(); code != http.StatusUnauthorized {
		t.Fatalf("still signed in: %d", code)
	}
	if _, revoked := rig.forge(t); revoked != 1 {
		t.Fatalf("the forge saw %d revokes, want 1", revoked)
	}
}

func TestAnExpiringTokenIsRefreshedOnceAndTheSessionGoesOn(t *testing.T) {
	rig := startSignIn(t, "github", "-access-life", shortLife)
	v := rig.visitor(t)
	v.signIn("mia")
	if n, _ := rig.forge(t); n != 0 {
		t.Fatalf("%d refreshes before the token neared its end", n)
	}
	eventually(t, 30*time.Second, "the first request near the token's end to refresh it", func() bool {
		if code, body := v.me(); code != http.StatusOK || !strings.Contains(body, `"login":"mia"`) {
			t.Fatalf("near its end: %d %s", code, body)
		}
		n, _ := rig.forge(t)
		return n > 0
	})
	for range 2 {
		if code, body := v.me(); code != http.StatusOK || !strings.Contains(body, `"login":"mia"`) {
			t.Fatalf("near its end: %d %s", code, body)
		}
	}
	if n, _ := rig.forge(t); n != 1 {
		t.Fatalf("the forge saw %d refreshes, want 1", n)
	}
}

func TestARefusedRefreshSignsThePersonOut(t *testing.T) {
	rig := startSignIn(t, "github", "-access-life", shortLife)
	v := rig.visitor(t)
	v.signIn("mia")
	resp, err := http.Post(rig.fake+"/_fake/deauthorize?login=mia", "", nil)
	must(t, err)
	_ = resp.Body.Close()
	code := http.StatusOK
	eventually(t, 30*time.Second, "the refused refresh to end the session", func() bool {
		code, _ = v.me()
		return code != http.StatusOK
	})
	if code != http.StatusUnauthorized {
		t.Fatalf("a refused refresh answered %d", code)
	}
	if page := v.get("/tasks"); page.status != http.StatusUnauthorized || !strings.Contains(page.body, signInAction) {
		t.Fatalf("after the refused refresh /tasks answered %d", page.status)
	}
}

func TestAForgedIdentityHeaderSignsNobodyIn(t *testing.T) {
	rig := startSignIn(t, "github")
	v := rig.visitor(t)
	for _, h := range []string{userHeader, "X-Forwarded-Email", "X-Forwarded-User"} {
		if code, body := v.me(h, "mia"); code != http.StatusUnauthorized {
			t.Errorf("%s: mia signed in: %d %s", h, code, body)
		}
	}
}

func TestTheHeaderSwitchKeepsTheProxySignIn(t *testing.T) {
	rig := startSignIn(t, "header")
	v := rig.visitor(t)
	if code, body := v.me(userHeader, "Mia"); code != http.StatusOK || !strings.Contains(body, `"name":"Mia"`) {
		t.Fatalf("the header named nobody: %d %s", code, body)
	}
	if code, _ := v.me(); code != http.StatusUnauthorized {
		t.Fatalf("no header answered %d", code)
	}
	if out := v.get("/signin/start", userHeader, "Mia"); out.status != http.StatusNotFound {
		t.Fatalf("/signin/start answered %d with the header switch", out.status)
	}
}

func TestASignedInPersonSeesTheirLoginWhereTheirKeyIsStored(t *testing.T) {
	rig := startSignIn(t, "github")
	fake, err := url.Parse(rig.fake)
	must(t, err)
	key := fake.Host + "/1001"
	v := rig.visitor(t)
	if done := v.signIn("mia"); done.status != http.StatusOK {
		t.Fatalf("sign-in: %d %s", done.status, done.body)
	}
	if added := v.send(http.MethodPost, "/api/hosts", nil, "Accept", "application/json"); added.status != http.StatusCreated ||
		!strings.Contains(added.body, `"enrolled_by":"`+key+`"`) || !strings.Contains(added.body, `"enrolled_by_login":"mia"`) {
		t.Fatalf("add a host: %d %s", added.status, added.body)
	}
	page := v.get("/hosts")
	if page.status != http.StatusOK || !strings.Contains(page.body, "<span>mia</span>") || strings.Contains(page.body, key) {
		t.Fatalf("the Hosts page does not show mia by login: %d %s", page.status, page.body)
	}
}
