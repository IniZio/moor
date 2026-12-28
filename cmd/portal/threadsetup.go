package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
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

// ReadSetup is the setup section of the newest settings of the repository name names, and nothing else of them, once
// the task's thread holds it through its link.
func (a asks) ReadSetup(ctx context.Context, id domain.TaskID, token, name string) (string, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return "", err
	}
	repo, err := a.heldRepo(ctx, t, name)
	if err != nil {
		return "", err
	}
	spec, v, err := a.repoSpecs.Spec(ctx, domain.RepoSettings(repo))
	if err != nil {
		return "", err //nolint:wrapcheck // the service names the spec
	}
	return domain.SetupRead(repo, v.N, spec.Setup), nil
}

// ProposeSetup keeps the edits in.SpecEdits of the setup of the repository name names, which the task's thread holds
// through its link, as a proposal of that repository's settings. One edit of any other key refuses the whole proposal.
func (a asks) ProposeSetup(ctx context.Context, id domain.TaskID, token string, in domain.Ask, name string) (domain.Ask, error) {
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
			if err == nil && !setupOnly(cur.Text, text) {
				err = linkRefused(domain.SetupMore(repo))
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

// setupOnly tells whether now is was with at most its setup line changed, by what the settings reader makes of each: a
// key of the document that reads as anything but the setup section differs, whatever path or case reached it.
func setupOnly(was, now string) bool {
	before, _, errBefore := yamlfile.ReadRepoSpec([]byte(was))
	after, _, errAfter := yamlfile.ReadRepoSpec([]byte(now))
	before.Setup, after.Setup = "", ""
	return errBefore == nil && errAfter == nil && reflect.DeepEqual(before, after)
}

// applyThread applies the ask of t's thread that changes the settings of another repository: a link, or the setup of
// one the thread holds.
func (a asks) applyThread(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if ask.Spec.SetsUp() {
		return a.applySetup(ctx, t, ask, answer, by, sight)
	}
	return a.applyLink(ctx, t, ask, answer, by, sight)
}

// applySetup saves the setup edit ask holds as the version after its base, once the person who sees with sight may change
// the settings of its repository, as its Settings page asks, the thread still holds the repository through its link,
// and the text still changes nothing but the setup line. It then queues the repository's Prepare as the Prepare now button
// would for that person, and records the answer, which says whether preparing started.
func (a asks) applySetup(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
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
	n, saved, err := a.saveSetup(w, ask, by)
	if err != nil {
		return ask, err
	}
	decision := ask.Decided(answer, n, domain.AppliedReach{})
	if saved {
		decision += a.preparing(w, t, ask, by, sight)
	} else {
		decision += a.notPreparing()
	}
	got, err := a.answerSpec(ctx, t, ask, answer, decision, by)
	if errors.As(err, new(answerWriteError)) {
		return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", n), err)
	}
	return got, err
}

// saveSetup saves the setup edit ask holds as the version after its base, and gives the version that holds it and whether
// this call saved it. A base gone stale whose newest text is the proposed one is the edit saved before, by a run that
// stopped after its save, which this call does not save again.
func (a asks) saveSetup(ctx context.Context, ask domain.Ask, by domain.Person) (int, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, saveWithin)
	defer cancel()
	repo := ask.Spec.Repo
	cur, err := a.repoSpecs.Current(ctx, domain.RepoSettings(repo))
	switch {
	case err != nil:
		return 0, false, err //nolint:wrapcheck // the service names the spec
	case cur.N != ask.Spec.Base && cur.Text == ask.Spec.Text:
		return cur.N, false, nil
	case cur.N != ask.Spec.Base:
		return 0, false, linkRefused(domain.SetupStale(repo, cur.N))
	case !setupOnly(cur.Text, ask.Spec.Text):
		return 0, false, linkRefused(domain.SetupMore(repo))
	}
	note := fmt.Sprintf("Setup changed by ask #%d of task #%s", ask.ID, ask.Task)
	saved, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by}})
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		return 0, false, linkRefused(domain.SetupStale(repo, stale.Newest))
	case errors.As(err, &invalid):
		return 0, false, settingsWords.refused(invalid)
	case err != nil:
		return 0, false, err //nolint:wrapcheck // the service names the spec
	}
	return saved.Version.N, true, nil
}
