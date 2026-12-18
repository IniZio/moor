package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheNewTaskBoxOffersTheForgeActionsForOneRunAndSelectsRead(t *testing.T) {
	var b strings.Builder
	menu := repoMenu{Seen: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}}}
	if err := taskBox(menu, false).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		`name="forge"`,
		`<option value="" data-note="no GitHub access">No GitHub access</option>`,
		`<option value="read" data-note="reads the repository" selected>Read the repository</option>`,
		`<option value="push,pull_request" data-note="opens pull requests">Push and open a pull request</option>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the box lacks %s in:\n%s", want, got)
		}
	}
}
