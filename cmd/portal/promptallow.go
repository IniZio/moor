package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// promptsKey is the key of a repository's settings that sets the GitHub access prompts there start with.
const promptsKey = "prompts.permissions.forge"

// promptsRefusal refuses Allow for prompts here on the proposal ask of t unless its card offers it.
func (a asks) promptsRefusal(t domain.Task, ask domain.Ask) error {
	refused := fmt.Errorf("ask %d of %s: %w: %s", ask.ID, ask.Task, domain.ErrRefused, domain.AllowPromptsOnly)
	if _, ok := t.SettingsRepo().Repo(); !ok {
		return refused
	}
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
		return domain.PromptsUnchanged(n, t.Repo, conversation.Words(ctx, err, "moor could not read the task", promptsNotSaved, "task", t.ID))
	}
	repo, ok := t.SettingsRepo().Repo()
	if !ok {
		return domain.PromptsUnchanged(n, t.Repo, domain.NoRepoSpecHere)
	}
	spec, cur, err := a.repoSpecs.Spec(ctx, t.SettingsRepo())
	switch {
	case err != nil:
		return domain.PromptsUnchanged(n, t.Repo, conversation.Words(ctx, err, "moor could not read the repository's settings", promptsNotSaved, "task", t.ID, "repo", t.Repo))
	case cur.SavedAt.After(ask.Created):
		return domain.PromptsMoved(n, t.Repo, cur.N)
	}
	actions := spec.Prompts.With(applied.PlainGrant(t.Repo))
	text, err := yamlfile.EditRepoSpec([]byte(cur.Text), []domain.SpecEdit{{Key: promptsKey, Value: promptsValue(actions, spec.Prompts.Rules())}})
	if err != nil {
		return domain.PromptsUnchanged(n, t.Repo, conversation.Words(ctx, err, "moor could not edit the settings text", promptsNotSaved, "task", t.ID, "repo", t.Repo))
	}
	note := fmt.Sprintf("Allowed for prompts here from ask #%d of task #%s", ask.ID, ask.Task)
	saved, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Base: cur.N, Text: string(text), Note: note, By: by}})
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		return domain.PromptsMoved(n, t.Repo, stale.Newest)
	case errors.As(err, &invalid):
		return domain.PromptsUnchanged(n, t.Repo, problemsLine(invalid.Problems))
	case err != nil:
		return domain.PromptsUnchanged(n, t.Repo, conversation.Words(ctx, err, "moor could not save the settings", promptsNotSaved, "task", t.ID, "repo", t.Repo))
	}
	return domain.PromptsAllowed(n, t.Repo, actions, saved.Version.N)
}

// promptsNotSaved is the log line of an Allow for prompts here whose settings edit failed.
const promptsNotSaved = "allow for prompts here not saved"

// promptsValue is the YAML value of promptsKey that starts prompts with actions and the push rules they already have.
func promptsValue(actions []domain.ForgeAction, rules []domain.PushRule) string {
	items := make([]string, 0, len(actions)+len(rules))
	for _, act := range actions {
		items = append(items, string(act))
	}
	for _, r := range rules {
		item := "{push: {branches: [" + quoted(r.Branches) + "]"
		if len(r.Paths) > 0 {
			item += ", paths: [" + quoted(r.Paths) + "]"
		}
		items = append(items, item+"}}")
	}
	return `{".": [` + strings.Join(items, ", ") + "]}"
}

func quoted(texts []string) string {
	out := make([]string, len(texts))
	for i, s := range texts {
		out[i] = strconv.Quote(s)
	}
	return strings.Join(out, ", ")
}
