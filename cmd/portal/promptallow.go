package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// promptsKey is the key of a repository's settings that sets the GitHub access prompts there start with.
const promptsKey = "prompts.permissions.forge"

// promptsRefusal refuses Allow for prompts here on the proposal ask of t unless its card offers it.
func (a asks) promptsRefusal(t domain.Task, ask domain.Ask) error {
	refused := fmt.Errorf("ask %d of %s: %w: %s", ask.ID, ask.Task, domain.ErrRefused, domain.AllowPromptsOnly)
	spec, err := a.taskSpecs.Own(ask.Spec.Text)
	if err != nil {
		return refused
	}
	_, changes, err := t.AccessChange(spec.Forge)
	if err != nil {
		return refused
	}
	if _, ok := domain.PromptsAdded(t, *ask.Spec, changes); !ok {
		return refused
	}
	return nil
}

// allowPrompts adds the GitHub access t holds on its own repository once the proposal ask is applied to what
// prompts there start with: one keyed edit of the repository's settings, saved as a new version by by. It gives the
// decision line. Settings saved since the agent proposed are left as they are, as are settings that refuse the edit.
func (a asks) allowPrompts(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person) string {
	n := ask.Spec.Base + 1
	applied, err := a.db.Load(ctx, t.ID)
	if err != nil {
		return domain.PromptsUnchanged(n, t.Repo, err.Error())
	}
	spec, cur, err := a.repoSpecs.Spec(ctx, t.Repo)
	switch {
	case err != nil:
		return domain.PromptsUnchanged(n, t.Repo, err.Error())
	case cur.SavedAt.After(ask.Created):
		return domain.PromptsMoved(n, t.Repo, cur.N)
	}
	actions := spec.Prompts.With(applied.PlainGrant(t.Repo))
	text, err := yamlfile.EditRepoSpec([]byte(cur.Text), []domain.SpecEdit{{Key: promptsKey, Value: promptsValue(actions)}})
	if err != nil {
		return domain.PromptsUnchanged(n, t.Repo, err.Error())
	}
	note := fmt.Sprintf("Allowed for prompts here from ask #%d of task #%s", ask.ID, ask.Task)
	saved, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: t.Repo, SettingsSave: domain.SettingsSave{Base: cur.N, Text: string(text), Note: note, By: by}})
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		return domain.PromptsMoved(n, t.Repo, stale.Newest)
	case errors.As(err, &invalid):
		return domain.PromptsUnchanged(n, t.Repo, problemsLine(invalid.Problems))
	case err != nil:
		return domain.PromptsUnchanged(n, t.Repo, err.Error())
	}
	return domain.PromptsAllowed(n, t.Repo, actions, saved.Version.N)
}

// promptsValue is the YAML value of promptsKey that starts prompts with actions.
func promptsValue(actions []domain.ForgeAction) string {
	out := `{".": [`
	for i, act := range actions {
		if i > 0 {
			out += ", "
		}
		out += string(act)
	}
	return out + "]}"
}
