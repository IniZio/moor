//go:build browser

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// A repository's settings page opened by its address shows the saved text and saves what a person types, in the editor,
// and in a plain field when the editor's script never comes.
func TestARepositorysSettingsShowAndSaveWithAndWithoutTheEditor(t *testing.T) {
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	ctx := context.Background()
	db, err := store.Open(ctx, pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	for _, c := range []struct {
		name, repo, field string
		lost              bool
	}{
		{"editor", "example-org/shop-web", ".cm-content", false},
		{"plain field", "example-org/shop-api", "#doc", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := domain.Repo{Host: "github.com", Path: domain.RepoPath(c.repo)}
			_, err := db.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: repo, Text: "setup: make setup\n", By: "Mia", At: time.Now()})
			must(t, err)
			ab := openAsMia(t, "repospec", pt, "/tasks")
			if c.lost {
				ab("network", "route", "**/static/editor-cm.js*", "--abort")
			}
			ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/repositories/github.com/"+c.repo+"/spec")
			ab("wait", c.field)
			if got := evalString(t, ab, `(() => { const e = document.querySelector("`+c.field+`"); return (e.value ?? e.innerText).trim() })()`); got != "setup: make setup" {
				t.Fatalf("the page shows %q", got)
			}
			ab("click", c.field)
			ab("press", "Control+End")
			ab("keyboard", "type", "# typed")
			ab("wait", "#specsave:not(:disabled)")
			ab("click", "#specsave")
			var saved string
			if !waitFor(10*time.Second, func() bool {
				v, err := db.LatestRepoSpec(ctx, domain.RepoSettings(repo))
				must(t, err)
				saved = v.Text
				return v.N == 2 && strings.Contains(saved, "# typed")
			}) {
				t.Fatalf("the typed text is not saved, the newest version reads %q", saved)
			}
		})
	}
}
