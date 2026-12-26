package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
)

const mcpResource = "https://portal.example.test/mcp"

// issuer is an OpenID provider that signs access tokens for a resource as Authgear does: the token names no email, and
// the userinfo endpoint does.
type issuer struct {
	t        *testing.T
	url      string
	key      *rsa.PrivateKey
	status   atomic.Int32
	asked    atomic.Int32
	email    string
	verified bool
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	i := &issuer{t: t, key: key, email: "ana@example.com", verified: true}
	i.status.Store(http.StatusOK)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	i.url = srv.URL
	answer := func(path string, body func() any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body())
		})
	}
	answer("/.well-known/openid-configuration", func() any {
		return map[string]any{
			"issuer": i.url, "authorization_endpoint": i.url + "/authorize", "token_endpoint": i.url + "/token",
			"jwks_uri": i.url + "/jwks", "userinfo_endpoint": i.url + "/userinfo", "id_token_signing_alg_values_supported": []string{"RS256"},
		}
	})
	b64 := base64.RawURLEncoding.EncodeToString
	answer("/jwks", func() any {
		return map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}}
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		i.asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(i.status.Load()))
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": "u1", "email": i.email, "email_verified": i.verified})
	})
	return i
}

// token is an access token for aud that ends at exp.
func (i *issuer) token(aud string, exp time.Time) string {
	i.t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": i.url, "aud": []string{aud}, "sub": "u1", "exp": exp.Unix(), "iat": time.Now().Unix(), "client_id": "dcrc_1", "scope": "openid email offline_access",
	})
	tok.Header["kid"], tok.Header["typ"] = "k1", "at+jwt"
	s, err := tok.SignedString(i.key)
	if err != nil {
		i.t.Fatal(err)
	}
	return s
}

// on makes the portal sign people in through i, on clk.
func (i *issuer) on(clk *testClock) func(*config) {
	return func(c *config) {
		c.publicURL = "https://portal.example.test"
		c.signIn = signInConfig{mode: signInOIDC, clock: clk.Now, oidc: signin.OIDCConfig{Issuer: i.url, ClientID: "portal"}}
	}
}

func mcpOAuthApp(t *testing.T) (*app, *issuer, *testClock) {
	t.Helper()
	i, clk := newIssuer(t), &testClock{t: time.Now().UTC()}
	return newApp(t, i.on(clk)), i, clk
}

func TestMCPLeadsAnAgentWithNoTokenToTheProvidersSignIn(t *testing.T) {
	t.Parallel()
	a, i, _ := mcpOAuthApp(t)
	const metadata = "https://portal.example.test/.well-known/oauth-protected-resource/mcp"
	b := newBrowser(t, a)
	w := b.do(http.MethodPost, "/mcp")
	if got := w.Header().Get("WWW-Authenticate"); w.Code != http.StatusUnauthorized || got != `Bearer resource_metadata="`+metadata+`"` {
		t.Fatalf("no token answered %d with %q", w.Code, got)
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		w := b.do(http.MethodGet, path)
		var m struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
			Scopes   []string `json:"scopes_supported"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s answered %d %q: %v", path, w.Code, w.Body.String(), err)
		}
		if m.Resource != mcpResource || len(m.Servers) != 1 || m.Servers[0] != i.url || strings.Join(m.Scopes, " ") != "openid email offline_access" {
			t.Errorf("%s says %+v", path, m)
		}
	}
}

func TestMCPTakesAnAccessTokenAsThePersonWhoApprovedIt(t *testing.T) {
	t.Parallel()
	i, clk := newIssuer(t), &testClock{t: time.Now().UTC()}
	a := reachAppWith(t, i.on(clk))
	tok := i.token(mcpResource, clk.Now().Add(30*time.Minute))
	start := personCall(tok, "task_start", map[string]any{"repository": "example-org/shop-web", "prompt": "go"})
	if text, isErr := toolText(t, a.do(start)); isErr {
		t.Fatalf("task_start: %s", text)
	}
	list, err := a.store().ListTasks(context.Background(), domain.TaskFilter{Limit: 1})
	if err != nil || len(list.Items) != 1 || list.Items[0].Task.StartedBy != "ana@example.com" {
		t.Fatalf("tasks %+v (%v), want one started by the person", list, err)
	}
	a.do(personCall(tok, "task_list", nil)).has(t, http.StatusOK)
	if n := i.asked.Load(); n != 1 {
		t.Errorf("userinfo was asked %d times for one token", n)
	}
}

func TestMCPRefusesAnAccessTokenThatIsNotForItOrNoLongerValid(t *testing.T) {
	t.Parallel()
	a, i, clk := mcpOAuthApp(t)
	soon := clk.Now().Add(30 * time.Minute)
	other := newIssuer(t)
	other.url = i.url
	for name, tok := range map[string]string{
		"for another service":      i.token("https://other.example.test/mcp", soon),
		"for the portal's sign-in": i.token("portal", soon),
		"signed by someone else":   other.token(mcpResource, soon),
		"past its end":             i.token(mcpResource, clk.Now().Add(-time.Minute)),
		"not a token of any shape": "nonsense",
	} {
		if got := a.do(personCall(tok, "task_list", nil)); got.code != http.StatusUnauthorized {
			t.Errorf("a token %s answered %d %s", name, got.code, got.body)
		}
	}
	if n := i.asked.Load(); n != 0 {
		t.Errorf("userinfo was asked %d times about tokens that do not verify", n)
	}
}

func TestMCPAccessTokenOpensNoOtherPath(t *testing.T) {
	t.Parallel()
	a, i, clk := mcpOAuthApp(t)
	tok := i.token(mcpResource, clk.Now().Add(30*time.Minute))
	a.do(asService(http.MethodGet, "/api/me", tok, "")).has(t, http.StatusUnauthorized)
}

func TestMCPRefusesARevokedTokenWithinFiveMinutesAndAnUnverifiedEmailAtOnce(t *testing.T) {
	t.Parallel()
	a, i, clk := mcpOAuthApp(t)
	tok := i.token(mcpResource, clk.Now().Add(30*time.Minute))
	call := personCall(tok, "task_list", nil)
	a.do(call).has(t, http.StatusOK)
	i.status.Store(http.StatusUnauthorized)
	clk.add(5 * time.Minute)
	a.do(call).has(t, http.StatusUnauthorized)
	i.status.Store(http.StatusBadGateway)
	a.do(call).has(t, http.StatusInternalServerError)
	i.status.Store(http.StatusOK)
	a.do(call).has(t, http.StatusOK)

	eve, clk2 := newIssuer(t), &testClock{t: time.Now().UTC()}
	eve.verified = false
	newApp(t, eve.on(clk2)).do(personCall(eve.token(mcpResource, clk2.Now().Add(time.Minute)), "task_list", nil)).has(t, http.StatusUnauthorized)
}
