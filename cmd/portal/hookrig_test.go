package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// hookRig is a portal with a GitHub App, a fake GitHub behind it, and the organisation's home with two pull request specs.
type hookRig struct {
	*app
	fake   *githubtest.Fake
	portal *portal
	cfg    config
	appKey []byte
}

func newHookRig(t *testing.T, files map[string]string, opts ...func(*config)) *hookRig {
	t.Helper()
	return hookRigOf(t, files, false, opts...)
}

// hookRigOf is newHookRig, with the App seeded at start when seeded is set, so no save on the web fetches the
// repository list before the first delivery.
func hookRigOf(t *testing.T, files map[string]string, seeded bool, opts ...func(*config)) *hookRig {
	t.Helper()
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	dsn := pgtest.SchemaDSN(t)
	secret, _ := base64.StdEncoding.DecodeString(testKeyB64)
	if len(secret) != secretbox.KeySize {
		t.Fatal("test key")
	}
	cfg := config{
		listen: "127.0.0.1:0", database: dsn, userHeader: userHeader, orgName: "example-org", secretKey: secret,
		homeDir: writeHome(t, files), publicURL: "https://portal.example.test",
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if seeded {
		cfg.seedSettingsFile = writeSeed(t, appSeed(fake.URL(), key))
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	p, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	closeOnce := sync.OnceFunc(p.close)
	t.Cleanup(closeOnce)
	a := &app{t: t, handler: p.handler, dsn: dsn, key: secret, close: closeOnce}
	r := &hookRig{app: a, fake: fake, portal: p, cfg: cfg, appKey: key}
	if !seeded {
		r.setApp(key)
		r.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)
	}
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: 90, Title: "Add search to the shop", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	return r
}
