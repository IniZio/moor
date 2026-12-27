package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type toolDiffSpecs struct {
	RepoSpecService
	diff []domain.DiffLine
}

func (d toolDiffSpecs) DiffFrom(context.Context, domain.Repo, int, string) ([]domain.DiffLine, error) {
	return d.diff, nil
}

// A proposal that adds a tool server tells the person, on its card, what the program runs as and what it reaches.
func TestARepoSpecProposalThatAddsAToolSaysWhatItRuns(t *testing.T) {
	t.Parallel()
	tools := []domain.DiffLine{{Kind: domain.DiffSame, Text: "setup: make"}, {Kind: domain.DiffAdded, Text: "tools:"}, {Kind: domain.DiffAdded, Text: "  - name: wiki"}, {Kind: domain.DiffAdded, Text: "    run: openwiki mcp"}}
	other := []domain.DiffLine{{Kind: domain.DiffSame, Text: "tools:"}, {Kind: domain.DiffSame, Text: "  - name: wiki"}, {Kind: domain.DiffAdded, Text: "setup: make"}}
	for name, c := range map[string]struct {
		diff []domain.DiffLine
		want bool
	}{"adds a tool": {tools, true}, "changes setup": {other, false}} {
		s := &server{deps: Deps{RepoSpecs: toolDiffSpecs{diff: c.diff}}}
		v := askView{ID: "7", State: askSpec, Spec: "this repository's settings", Base: 3, Options: []string{"Apply", "Drop"}}
		s.fillSpecDiff(context.Background(), domain.Task{}, domain.SpecChange{Base: 3, Text: "x"}, &v)
		var b strings.Builder
		if err := specAsk(runView{}, v).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		sentence := "Every task start on this repository runs this program with the agent. It runs in the Box and reaches what the Box reaches, but it cannot see the agent&#39;s key or the task&#39;s token."
		if got := strings.Contains(b.String(), sentence); got != c.want {
			t.Errorf("%s: the card says what the program runs as: %v, want %v: %s", name, got, c.want, b.String())
		}
	}
}
