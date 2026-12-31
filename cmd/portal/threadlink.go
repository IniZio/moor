package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// linkReach is what a thread's link may name: the repositories moor knows, nil for none, and the page that installs the
// GitHub App on one it does not, empty while moor cannot read it.
type linkReach struct {
	known   func(context.Context) ([]domain.Repo, error)
	install func(context.Context) string
}

// knowing gives a what a thread's link may name.
func (a asks) knowing(known func(context.Context) ([]domain.Repo, error), install func(context.Context) string) asks {
	a.reach = linkReach{known, install}
	return a
}

// ProposeLink keeps the link of the repository name names to the channel of task id's thread as a proposal of that
// repository's slack line, which moor writes. Only a thread with no repository of its own proposes one.
func (a asks) ProposeLink(ctx context.Context, id domain.TaskID, token string, in domain.Ask, name string) (domain.Ask, error) {
	t, err := a.proposingTask(ctx, id, token)
	if err != nil {
		return domain.Ask{}, err
	}
	repo, channel, err := a.linkTarget(ctx, t, name)
	if err != nil {
		return domain.Ask{}, err
	}
	cur, err := a.repoSpecs.Current(ctx, domain.SpecChange{Repo: repo}.Settings(t))
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the service names the spec
	}
	return a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		line := domain.Ask{Spec: &domain.SpecChange{}, SpecEdits: []domain.SpecEdit{{Key: string(domain.NotifySlack), Value: strconv.Quote(channel)}}}
		if why := domain.ReachLink.KeysRefusal(repo, line.SpecEdits); why != "" {
			return nil, linkRefused(why)
		}
		c, err := checkedChange(ctx, "", cur, line, a.checkedRepoSpec)
		if err != nil {
			return nil, err
		}
		c.Repo = repo
		return c, nil
	})
}

func linkRefused(why string) error { return fmt.Errorf("%w: %s", domain.ErrRefused, why) }

// linkTarget is the repository name names and the channel of t's thread, once t may link it there.
func (a asks) linkTarget(ctx context.Context, t domain.Task, name string) (domain.Repo, string, error) {
	switch {
	case a.repoSpecs == nil || a.reach.known == nil:
		return domain.Repo{}, "", linkRefused("this portal keeps no repository settings")
	case !t.OwnsNoRepo:
		return domain.Repo{}, "", linkRefused(domain.LinkOwnRepo)
	}
	channel, err := a.threadChannel(ctx, t)
	if err != nil {
		return domain.Repo{}, "", err
	}
	repo, err := a.knownRepo(ctx, name)
	if err != nil {
		return domain.Repo{}, "", err
	}
	linked, err := a.linkedChannel(ctx, t, repo)
	if err == nil {
		err = a.linkedRefusal(ctx, repo, linked, channel)
	}
	if err != nil {
		return domain.Repo{}, "", err
	}
	return repo, channel, nil
}

// linkedRefusal refuses the link of repo, whose slack line names linked, to the thread's channel: linked here already
// when the line names this channel by its id or by its name, the test a mention uses, and linked elsewhere for any
// other channel. A line that names no channel refuses nothing.
func (a asks) linkedRefusal(ctx context.Context, repo domain.Repo, linked, channel string) error {
	if linked == "" {
		return nil
	}
	here, err := a.linksChannel(ctx, linked, channel)
	switch {
	case err != nil:
		return err
	case here:
		return linkRefused(domain.LinkHere(repo))
	}
	return linkRefused(domain.LinkElsewhere(repo, linked))
}

// linksChannel is whether a slack line naming linked names the channel with this id, by its id or by its name.
func (a asks) linksChannel(ctx context.Context, linked, channel string) (bool, error) {
	ref := slack.ChannelRef{ID: channel}
	if !namesChannel(linked, ref) && a.channels != nil {
		got, err := a.channels(ctx, channel)
		if err != nil {
			return false, linkRefused("moor could not ask Slack the name of this channel, so it cannot tell whether " + linked + " is this channel. Propose the link again in a minute.")
		}
		ref = got
	}
	return namesChannel(linked, ref), nil
}

// linkedChannel is the channel repo's newest settings name in their slack key, empty for none.
func (a asks) linkedChannel(ctx context.Context, t domain.Task, repo domain.Repo) (string, error) {
	spec, _, err := a.repoSpecs.Spec(ctx, domain.SpecChange{Repo: repo}.Settings(t))
	if err != nil {
		return "", err //nolint:wrapcheck // the service names the spec
	}
	return strings.TrimSpace(spec.Slack.Channel), nil
}

// threadChannel is the Slack channel of t's thread, and a refusal for a task with none.
func (a asks) threadChannel(ctx context.Context, t domain.Task) (string, error) {
	k, _, ok, err := a.db.ThreadOfTask(ctx, t.ID)
	if err != nil {
		return "", err //nolint:wrapcheck // the store names the task
	}
	channel, slack := k.SlackChannel()
	if !ok || !slack {
		return "", linkRefused(domain.LinkNoThread)
	}
	return channel, nil
}

func (a asks) knownRepo(ctx context.Context, name string) (domain.Repo, error) {
	all, err := a.reach.known(ctx)
	if err != nil {
		return domain.Repo{}, fmt.Errorf("the repositories moor knows: %w", err)
	}
	if want, err := domain.ParseRepo(strings.TrimSpace(name)); err == nil && slices.Contains(all, want) {
		return want, nil
	}
	install := ""
	if a.reach.install != nil {
		install = a.reach.install(ctx)
	}
	return domain.Repo{}, linkRefused(domain.LinkUnknown(name, install))
}

// applyLink applies the link ask of t: it saves the repository's slack line, records the answer, then gives the running
// thread the access prompts start with there. A failure of that grant leaves the answer, and an Apply again repairs it.
func (a asks) applyLink(ctx context.Context, t domain.Task, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if answer != domain.ApplyAnswer {
		return ask, fmt.Errorf("ask %d of %s: %w: %s", ask.ID, ask.Task, domain.ErrRefused, domain.AllowPromptsOnly)
	}
	gained, channel, err := a.linkReads(ctx, t, ask.Spec.Repo, sight)
	if err != nil {
		return ask, err
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	n, err := a.saveLink(w, ask, channel, by)
	if err != nil {
		return ask, err
	}
	got, err := a.answerSpec(ctx, t, ask, answer, domain.LinkedLine(ask.Spec.Repo, channel, n, gained), by)
	if errors.As(err, new(answerWriteError)) {
		return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", n), err)
	}
	after, stop := afterAnswer(ctx)
	defer stop()
	return got, errors.Join(err, a.grantLink(after, t.ID, ask.Spec.Repo, gained, by, sight))
}

// relink gives the thread of the applied link ask the access its Apply gives, when a crash or a failure left it out.
func (a asks) relink(ctx context.Context, ask domain.Ask, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	t, err := a.db.Load(ctx, ask.Task)
	if err != nil {
		return ask, fmt.Errorf("decide ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	gained, channel, err := a.linkReads(ctx, t, ask.Spec.Repo, sight)
	if err != nil {
		return ask, err
	}
	if err := a.stillLinked(ctx, t, ask.Spec.Repo, channel); err != nil {
		return ask, err
	}
	return ask, a.grantLink(ctx, t.ID, ask.Spec.Repo, gained, by, sight)
}

// stillLinked refuses the repair of the link of repo, once its newest settings no longer hold the slack line that names
// channel, by the test a propose uses.
func (a asks) stillLinked(ctx context.Context, t domain.Task, repo domain.Repo, channel string) error {
	stands, err := a.linkStands(ctx, t, repo, channel)
	if err == nil && !stands {
		return linkRefused(domain.LinkRemoved(repo))
	}
	return err
}

// linkStands tells whether the newest settings of repo hold a slack line that names channel, by the test a propose uses.
func (a asks) linkStands(ctx context.Context, t domain.Task, repo domain.Repo, channel string) (bool, error) {
	linked, err := a.linkedChannel(ctx, t, repo)
	if err != nil || linked == "" {
		return false, err
	}
	return a.linksChannel(ctx, linked, channel)
}

// linkReads are the access a link of repo gives t's thread and the thread's channel, once the person who sees with sight
// may change repo's settings, as its settings page asks, and grant that access, as ApplySpec asks.
func (a asks) linkReads(ctx context.Context, t domain.Task, repo domain.Repo, sight domain.Sight) ([]domain.ForgeGrant, string, error) {
	if why := sight.Refusal(repo); why != "" {
		return nil, "", linkRefused(why)
	}
	channel, err := a.threadChannel(ctx, t)
	if err != nil {
		return nil, "", err
	}
	prompts, _, err := a.repoSpecs.PromptForge(ctx, repo)
	if err != nil {
		return nil, "", err //nolint:wrapcheck // the service names the spec
	}
	gained := domain.AmongGrants(repo, prompts)
	if forge, add := withGrants(domain.GrantsOf(t.Repos, t.Repo), repo, gained); add {
		_, changes, err := t.AccessChange(forge)
		if err != nil {
			return nil, "", linkRefused(err.Error())
		}
		if why := domain.GrantRefusal(changes, sight); why != "" {
			return nil, "", linkRefused(why)
		}
	}
	return gained, channel, nil
}

// saveLink saves the link ask holds as the version after its base, and gives the version that holds it. A base gone
// stale whose newest version links the channel already is the link saved before, by a run that stopped after its save.
func (a asks) saveLink(ctx context.Context, ask domain.Ask, channel string, by domain.Person) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, a.limits.saving())
	defer cancel()
	note := fmt.Sprintf("Linked to Slack channel %s by ask #%d of task #%s", channel, ask.ID, ask.Task)
	saved, err := a.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: ask.Spec.Repo, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, Note: note, By: by}})
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		spec, cur, rerr := a.repoSpecs.Spec(ctx, ask.Spec.Settings(domain.Task{}))
		if rerr == nil && namesChannel(spec.Slack.Channel, slack.ChannelRef{ID: channel}) {
			return cur.N, nil
		}
		return 0, linkRefused(domain.LinkStale(ask.Spec.Repo, stale.Newest))
	case errors.As(err, &invalid):
		return 0, settingsWords.refused(invalid)
	case err != nil:
		return 0, err //nolint:wrapcheck // the service names the spec
	}
	return saved.Version.N, nil
}

// grantLink gives the running thread id the access gained on repo through the road a spec change takes to a running
// task: its own spec gains the grant, and its proxies read it at their next poll. A thread that holds repo already, an
// ended one, or access that gives nothing changes nothing.
func (a asks) grantLink(ctx context.Context, id domain.TaskID, repo domain.Repo, gained []domain.ForgeGrant, by domain.Person, sight domain.Sight) error {
	t, err := a.db.Load(ctx, id)
	if err != nil || !t.State.Live() || len(gained) == 0 {
		return err //nolint:wrapcheck // the store names the task
	}
	if t.Spec != nil {
		return linkRefused("this thread runs from saved task " + t.Spec.File + ", so a link gives it no access")
	}
	cur, err := a.taskSpecOf(ctx, t)
	if err == nil && cur.N == 0 {
		cur, err = a.firstOwnSpec(ctx, t, cur)
	}
	if err != nil {
		return err
	}
	spec, err := a.taskSpecs.Own(cur.Text)
	if err != nil {
		return fmt.Errorf("the stored prompt of %s: %w", id, err)
	}
	forge, add := withGrants(spec.Forge, repo, gained)
	if !add {
		return nil
	}
	text, err := yamlfile.ApplyEdits([]byte(cur.Text), []domain.SpecEdit{{Key: "permissions.forge", Value: domain.ForgeValue(forge)}})
	if err != nil {
		return fmt.Errorf("the stored prompt of %s: %w", id, err)
	}
	w := domain.TaskSpecWrite{File: cur.File, Base: cur.N, Text: string(text), Note: "Linked " + repo.String() + " to this thread's channel", By: by}
	_, err = a.tasks.ApplySpec(ctx, id, w, forge, sight)
	return err //nolint:wrapcheck // the service names the task
}

// withGrants is have with gained, the grants on repo, and false when have holds repo already.
func withGrants(have []domain.ForgeGrant, repo domain.Repo, gained []domain.ForgeGrant) ([]domain.ForgeGrant, bool) {
	if slices.ContainsFunc(have, func(g domain.ForgeGrant) bool { return !g.Here && g.Repo == repo }) {
		return have, false
	}
	return append(slices.Clone(have), gained...), true
}
