package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// holding makes kai's held Box api, running on build-1, and gives the store to change it with.
func (a *app) holding() (domain.Box, *store.Store) {
	a.t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, a.dsn)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(db.Close)
	now := time.Now()
	b, err := db.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", Host: "build-1", State: domain.HeldBoxRunning, CreatedAt: now, ChangedAt: now})
	if err != nil {
		a.t.Fatal(err)
	}
	return b, db
}

func TestAHeldBoxsProxyGetsTheRulesThatAddNoCredentialWhileItsRowLives(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.setSecrets(map[string]string{"staging/value": stagingValue})
	cur := r.current()
	r.do(put("Mia", cur.Version, cur.Text+buildRules)).has(t, http.StatusOK)
	b, db := r.holding()
	tk := newTokens(r.key)
	box := tk.mint(b.Key, domain.BoxProxy)
	path := "/internal/policy/" + string(b.Key)
	policy := r.do(asProxy(http.MethodGet, path, box, ""))
	policy.has(t, http.StatusOK, `"registry.npmjs.org"`)
	policy.lacks(t, "api.example.com", "api.github.com", `"github.com"`, stagingValue)
	for _, credential := range []string{"github", "staging"} {
		got := r.do(asProxy(http.MethodPost, "/internal/credentials/value", box, `{"task":"`+string(b.Key)+`","credential":"`+credential+`"}`))
		got.lacks(t, stagingValue, "fake-token-4242")
		if got.code != http.StatusNotFound {
			t.Errorf("the %s value for a held Box: %d %s", credential, got.code, got.body)
		}
	}
	if got := r.do(asProxy(http.MethodGet, path, tk.mint(b.Key, domain.DeskProxy), "")); got.code != http.StatusUnauthorized {
		t.Errorf("its desk token: %d %s", got.code, got.body)
	}
	ctx := context.Background()
	if err := db.SetBoxState(ctx, b.Key, b.Host, domain.HeldBoxDeleted, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := r.do(asProxy(http.MethodGet, path, box, "")); got.code != http.StatusUnauthorized {
		t.Errorf("once the Box is deleted: %d %s", got.code, got.body)
	}
	if err := db.DeleteBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	if got := r.do(asProxy(http.MethodGet, path, box, "")); got.code != http.StatusUnauthorized {
		t.Errorf("once its row is gone: %d %s", got.code, got.body)
	}
}
