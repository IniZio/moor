package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// heldRepo is the repository name names once t may change its settings: t owns none of its own, holds the repository
// through its link, and the repository's settings still name this thread's channel. Every repository t does not hold is
// refused in the one sentence, whether moor knows it, whether it has settings or whether the name reads as one at all, so
// the refusal tells nothing of them.
func (a asks) heldRepo(ctx context.Context, t domain.Task, name string) (domain.Repo, error) {
	if a.repoSpecs == nil {
		return domain.Repo{}, linkRefused("this portal keeps no repository settings")
	}
	repo, err := domain.ParseRepo(strings.TrimSpace(name))
	if err != nil || !t.Holds(repo) {
		return domain.Repo{}, linkRefused(domain.SetupNotHeld(name))
	}
	linked, err := a.holdsLink(ctx, t, repo)
	if err == nil && !linked {
		err = linkRefused(domain.SetupNotHeld(name))
	}
	return repo, err
}

// holdsLink tells whether the newest settings of repo, which t holds, still name t's thread's channel in their slack line:
// t holds repo through a link, and not through its start or a grant.
func (a asks) holdsLink(ctx context.Context, t domain.Task, repo domain.Repo) (bool, error) {
	channel, err := a.threadChannel(ctx, t)
	if err != nil {
		return false, err
	}
	return a.linkStands(ctx, t, repo, channel)
}

// ReadHeld is the newest settings of the repository name names, every key the thread may propose, once the task's
// thread holds it through its link. A secrets block shows no value: the settings hold none.
func (a asks) ReadHeld(ctx context.Context, id domain.TaskID, token, name string) (string, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return "", err
	}
	repo, err := a.heldRepo(ctx, t, name)
	if err != nil {
		return "", err
	}
	v, err := a.repoSpecs.Current(ctx, domain.RepoSettings(repo))
	if err != nil {
		return "", err //nolint:wrapcheck // the service names the spec
	}
	_, text, err := yamlfile.ReadRepoSpec([]byte(v.Text))
	if err != nil {
		return "", err //nolint:wrapcheck // the reader names the problem
	}
	return domain.HeldRead(repo, v.N, string(text)), nil
}

// ProposeHeld keeps the edits in.SpecEdits of the settings of the repository name names, which the task's thread holds
// through its link, as a proposal of that repository's settings. One edit of a key off the held row refuses the whole
// proposal, and so does a text that changes a key the edits do not name.
func (a asks) ProposeHeld(ctx context.Context, id domain.TaskID, token string, in domain.Ask, name string) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	repo, err := a.heldRepo(ctx, t, name)
	if err != nil {
		return domain.Ask{}, err
	}
	if why := domain.ReachHeld.KeysRefusal(repo, in.SpecEdits); why != "" {
		return domain.Ask{}, linkRefused(why)
	}
	cur, err := a.repoSpecs.Current(ctx, domain.RepoSettings(repo))
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the service names the spec
	}
	return a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		c, err := checkedChange(ctx, "", cur, in, func(ctx context.Context, cur domain.SettingsVersion, in domain.Ask) (string, error) {
			text, err := a.checkedRepoSpec(ctx, cur, in)
			if err == nil && !onlyKeys(cur.Text, text, in.SpecEdits) {
				err = linkRefused(domain.HeldMore(repo))
			}
			return text, err
		})
		if err != nil {
			return nil, err
		}
		c.Repo, c.Reach = repo, domain.ReachHeld
		return c, nil
	})
}

// onlyKeys tells whether now is was with at most the keys edits name changed, by what the settings reader makes of each:
// a value that reaches another key, by an anchor or any form, changes that key.
func onlyKeys(was, now string, edits []domain.SpecEdit) bool {
	changed, err := keysChanged(settings.Diff(was, now))
	return err == nil && !slices.ContainsFunc(changed, func(k string) bool {
		return !slices.ContainsFunc(edits, func(e domain.SpecEdit) bool { return e.Key == k })
	})
}

// keysChanged are the keys of a repository's settings that diff, a whole diff of them, changes in the settings' order:
// each whose value the reader makes of the text before and after differs, and each whose lines differ.
func keysChanged(diff []domain.DiffLine) ([]string, error) {
	var was, now strings.Builder
	for _, l := range diff {
		if l.Kind != domain.DiffAdded {
			was.WriteString(l.Text + "\n")
		}
		if l.Kind != domain.DiffRemoved {
			now.WriteString(l.Text + "\n")
		}
	}
	before, _, errBefore := yamlfile.ReadRepoSpec([]byte(was.String()))
	after, _, errAfter := yamlfile.ReadRepoSpec([]byte(now.String()))
	if err := errors.Join(errBefore, errAfter); err != nil {
		return nil, err
	}
	changed := after.ChangedKeys(before)
	for _, part := range domain.DiffByKey(diff) {
		changed = append(changed, part.Key)
	}
	var out []string
	for _, k := range domain.RepoSpecKeys() {
		if slices.Contains(changed, k.Name) {
			out = append(out, k.Name)
		}
	}
	return out, nil
}

// applyThread applies the ask of t's thread that changes the settings of another repository: a link, or the keys of one
// the thread holds.
func (a asks) applyThread(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if ask.Spec.SetsUp() {
		return a.applyHeld(ctx, t, ask, answer, by, sight)
	}
	return a.applyLink(ctx, t, ask, answer, by, sight)
}

// applyHeld saves the edit ask holds as the version after its base, the text its card showed, once the person who sees
// with sight may change the settings of its repository, as its Settings page asks, and the thread still holds the
// repository through its link. When it saved a change of the setup key, it then queues the repository's Prepare as the
// Prepare now button would for that person. It records the answer, which names the keys changed and, for the setup key,
// says whether preparing started.
func (a asks) applyHeld(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	repo := ask.Spec.Repo
	switch {
	case answer != domain.ApplyAnswer:
		return ask, fmt.Errorf("ask %d of %s: %w: %s", ask.ID, ask.Task, domain.ErrRefused, domain.AllowPromptsOnly)
	case sight.Refusal(repo) != "":
		return ask, linkRefused(sight.Refusal(repo))
	case !t.Holds(repo):
		return ask, linkRefused(domain.SetupNotHeld(repo.String()))
	}
	linked, err := a.holdsLink(ctx, t, repo)
	switch {
	case err != nil:
		return ask, err
	case !linked:
		return ask, linkRefused(domain.SetupUnlinked(repo))
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	n, saved, keys, err := a.saveHeld(w, ask, by)
	if err != nil {
		return ask, err
	}
	decision := ask.Decided(answer, n, domain.AppliedReach{}) + domain.KeysChanged(keys)
	switch {
	case !slices.Contains(keys, "setup"):
	case saved:
		decision += a.preparing(w, t, ask, by, sight)
	default:
		decision += a.notPreparing()
	}
	got, err := a.answerSpec(ctx, t, ask, answer, decision, by)
	if errors.As(err, new(answerWriteError)) {
		return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", n), err)
	}
	return got, err
}

// saveHeld saves the edit ask holds as the version after its base, and gives the version that holds it, whether this
// call saved it, and the keys it changes over its base, as the card showed them. A base gone stale whose newest text is
// the proposed one is the edit saved before, by a run that stopped after its save, which this call does not save again.
func (a asks) saveHeld(ctx context.Context, ask domain.Ask, by domain.Person) (int, bool, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, saveWithin)
	defer cancel()
	repo := ask.Spec.Repo
	sr := domain.RepoSettings(repo)
	cur, err := a.repoSpecs.Current(ctx, sr)
	if err != nil {
		return 0, false, nil, err //nolint:wrapcheck // the service names the spec
	}
	if cur.N != ask.Spec.Base && cur.Text != ask.Spec.Text {
		return 0, false, nil, linkRefused(domain.SetupStale(repo, cur.N))
	}
	diff, err := a.repoSpecs.DiffFrom(ctx, sr, ask.Spec.Base, ask.Spec.Text)
	if err != nil {
		return 0, false, nil, err //nolint:wrapcheck // the service names the spec
	}
	keys, err := keysChanged(diff)
	if err != nil {
		return 0, false, nil, err
	}
	if cur.N != ask.Spec.Base {
		return cur.N, false, keys, nil
	}
	note := fmt.Sprintf("Settings changed by ask #%d of task #%s", ask.ID, ask.Task)
	saved, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by}})
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		return 0, false, nil, linkRefused(domain.SetupStale(repo, stale.Newest))
	case errors.As(err, &invalid):
		return 0, false, nil, settingsWords.refused(invalid)
	case err != nil:
		return 0, false, nil, err //nolint:wrapcheck // the service names the spec
	}
	return saved.Version.N, true, keys, nil
}
