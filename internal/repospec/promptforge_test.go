package repospec_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
)

// accessParser reads "access: push" as a spec whose prompts start with that access, and anything else as stubParser does.
type accessParser struct{ stubParser }

func (p accessParser) Parse(text string) (domain.RepoSpec, error) {
	actions, ok := strings.CutPrefix(text, "access: ")
	if !ok {
		return p.stubParser.Parse(text)
	}
	var out []domain.ForgeAction
	for _, a := range strings.Fields(actions) {
		out = append(out, domain.ForgeAction(a))
	}
	return domain.RepoSpec{Prompts: domain.RepoPrompts{Forge: []domain.ForgeGrant{{Here: true, Actions: out}}}}, nil
}

func (p accessParser) Read(text string) (domain.RepoSpec, string, error) {
	spec, err := p.Parse(text)
	return spec, text, err
}

func TestPromptForgeIsTheAccessOfTheNewestVersionAndItsNumber(t *testing.T) {
	store := &memStore{saved: map[string][]domain.SettingsVersion{}}
	s := repospec.New(store, accessParser{}, clock{}, org{}, nil, "")
	ctx := context.Background()
	if grants, v, err := s.PromptForge(ctx, repo); err != nil || len(grants) != 0 || v != 0 {
		t.Errorf("a repository with no spec: %+v, v%d, %v, want none at v0", grants, v, err)
	}
	for i, text := range []string{"setup: make", "access: read push"} {
		if _, err := save(s, repo, i, text); err != nil {
			t.Fatal(err)
		}
	}
	grants, v, err := s.PromptForge(ctx, repo)
	if err != nil || v != 2 || len(grants) != 1 || !grants[0].Here || !slices.Equal(grants[0].Actions, []domain.ForgeAction{"read", "push"}) {
		t.Errorf("two versions: %+v, v%d, %v, want read and push at v2", grants, v, err)
	}
}

func TestPromptForgeOfASpecThatNoLongerReadsIsAnInvalidSettingsError(t *testing.T) {
	store := &memStore{saved: map[string][]domain.SettingsVersion{repo.Key(): {{N: 1, Text: "bad"}}}}
	_, _, err := repospec.New(store, accessParser{}, clock{}, org{}, nil, "").PromptForge(context.Background(), repo)
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) {
		t.Errorf("got %v, want an *InvalidSettingsError the start can tell the person", err)
	}
}
