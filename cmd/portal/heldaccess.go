package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// held is the held Box the token names while its row lives and is not deleted. A held Box has a Box egress proxy and no other.
func (a proxyAPI) held(ctx context.Context, key domain.TaskID, token string) (domain.Box, error) {
	if kind, ok := a.tokens.verify(key, token); !ok || kind != domain.BoxProxy {
		return domain.Box{}, domain.ErrBadToken
	}
	b, err := a.db.BoxByKey(ctx, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Box{}, fmt.Errorf("no held Box %s: %w", key, domain.ErrBadToken)
	case err != nil:
		return domain.Box{}, err //nolint:wrapcheck // the store names the Box
	case b.State == domain.HeldBoxDeleted:
		return domain.Box{}, fmt.Errorf("held Box %s is deleted: %w", key, domain.ErrBadToken)
	}
	return b, nil
}

// working is the task b's row names while it still works, so its Box proxy may use that task's rules and credentials.
// A task that is no longer live has left the Box even before the row is given back, and a task started in another
// Box never works in this one.
func (a proxyAPI) working(ctx context.Context, b domain.Box) (domain.Task, bool, error) {
	if b.Task == "" {
		return domain.Task{}, false, nil
	}
	t, err := a.db.Load(ctx, b.Task)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Task{}, false, nil
	case err != nil:
		return domain.Task{}, false, fmt.Errorf("task %s of held Box %s: %w", b.Task, b.Key, err)
	}
	return t, t.State.Live() && t.InBox == b.Key, nil
}

// heldPolicy is the policy of the task working in the Box as its own Box proxy reads it, or else the held Box's own.
func (a proxyAPI) heldPolicy(ctx context.Context, key domain.TaskID, token string, pushRules bool) (domain.Policy, error) {
	b, err := a.held(ctx, key, token)
	if err != nil {
		return domain.Policy{}, err
	}
	t, works, err := a.working(ctx, b)
	if err != nil {
		return domain.Policy{}, err
	}
	var p domain.Policy
	switch {
	case works:
		if t, err = a.withBoxGrants(ctx, b.Key, b.Owner, b.Repo, t); err == nil {
			p, err = a.policyOf(ctx, domain.BoxProxy, withPushRules(t, pushRules))
		}
	case b.Repo != (domain.Repo{}):
		p, err = a.repoPolicy(ctx, b, pushRules)
	default:
		if p, err = a.svc.HeldPolicy(ctx); err == nil {
			p = p.WithPreset()
		}
	}
	if err == nil {
		p, err = a.withBoxLines(ctx, p, b.Key)
	}
	if err != nil {
		return domain.Policy{}, fmt.Errorf("held Box %s policy: %w", key, err)
	}
	p.Version, p.SpecVersion = b.HeldVersion(p.Version, works), b.HeldVersion(t.SpecVersion, works)
	return p, nil
}

// heldValue is a credential of the task working in the Box, or with none of a prompt on the repository the Box was
// made for, as its own Box proxy is given it. A Box with neither has no repository to scope one to, and is refused.
func (a proxyAPI) heldValue(ctx context.Context, key domain.TaskID, token, credential, repository string, pushRules bool) (domain.CredentialValue, error) {
	b, err := a.held(ctx, key, token)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	t, works, err := a.working(ctx, b)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	switch {
	case works:
		t, err = a.withBoxGrants(ctx, b.Key, b.Owner, b.Repo, t)
	case b.Repo != (domain.Repo{}):
		t, err = a.prompted(ctx, b)
	default:
		return domain.CredentialValue{}, fmt.Errorf("credential %q on a held Box's proxy: %w", credential, domain.ErrNotFound)
	}
	if err != nil {
		return domain.CredentialValue{}, err
	}
	return a.valueOf(ctx, domain.BoxProxy, withPushRules(t, pushRules), credential, repository)
}

// prompted is the task a person's prompt on the repository b was made for would be now, with the access that
// repository's newest settings give a prompt and b's lines grant. Read at each policy read, it follows a change of those settings.
func (a proxyAPI) prompted(ctx context.Context, b domain.Box) (domain.Task, error) {
	grants, _, err := a.specs.PromptForge(ctx, b.Repo)
	if err != nil {
		return domain.Task{}, fmt.Errorf("held Box %s access on %s: %w", b.Key, b.Repo, err)
	}
	repos, err := domain.ResolveGrants(domain.PromptGrants(grants), b.Repo)
	if err != nil {
		return domain.Task{}, fmt.Errorf("held Box %s access on %s: %w", b.Key, b.Repo, err)
	}
	return a.withBoxGrants(ctx, b.Key, b.Owner, b.Repo, b.PromptTask(repos))
}

// repoPolicy is the policy of a held Box made for a repository while no task works in it: a prompt's on that repository
// under the newest settings and repository settings, with nothing a task's own record adds.
func (a proxyAPI) repoPolicy(ctx context.Context, b domain.Box, pushRules bool) (domain.Policy, error) {
	t, err := a.prompted(ctx, b)
	if err != nil {
		return domain.Policy{}, err
	}
	t = withPushRules(t, pushRules)
	p, reads, err := taskPolicy(ctx, a.svc, a.reads, domain.BoxProxy, a.portal, t)
	if err != nil {
		return domain.Policy{}, err
	}
	if p, _, err = a.specs.Merge(ctx, p, t.SettingsRepo()); err != nil {
		return domain.Policy{}, err //nolint:wrapcheck // the service names the repository
	}
	if p.OwnPulls, err = a.ownPulls(ctx, t); err != nil {
		return domain.Policy{}, err
	}
	p.DefaultBranch, p.Pushes = a.branches.of(ctx, t.Repo), a.pushTargets(ctx, t)
	p.DefaultPush, p.NoOwnPush = t.DefaultPushes(), !t.PushesOwn()
	p.APIGrants = a.apiGrants(ctx, t, reads)
	return p.WithPreset(), nil
}

// heldBlocked records a request a held Box's proxy refused on the task working in it, or else on the Box, for its maker.
func (a proxyAPI) heldBlocked(ctx context.Context, key domain.TaskID, token string, h domain.BlockedHit) error {
	b, err := a.held(ctx, key, token)
	if err != nil {
		return err
	}
	t, works, err := a.working(ctx, b)
	switch {
	case err != nil:
		return err
	case works:
		return a.recordBlocked(ctx, t.ID, domain.BoxProxy, h)
	}
	return a.recordBlocked(ctx, b.Key, domain.BoxProxy, h)
}

// heldOutput records a write of a held Box its forge accepted on the task working in it, or else only logs it.
func (a proxyAPI) heldOutput(ctx context.Context, key domain.TaskID, token string, d domain.OutputData) error {
	b, err := a.held(ctx, key, token)
	if err != nil {
		return err
	}
	t, works, err := a.working(ctx, b)
	switch {
	case err != nil:
		return err
	case works:
		return a.recordOutput(ctx, t.ID, d)
	}
	a.log.Info("held Box wrote to the forge", "box", key, "kind", d.Kind, "url", d.URL)
	return nil
}

// kindFor is kind, with the task as withPushRules gives it, holding on its Box proxy the grants of its Box's lines.
func (a proxyAPI) kindFor(ctx context.Context, task domain.TaskID, token string, pushRules bool) (domain.ProxyKind, domain.Task, error) {
	kind, t, err := a.kind(ctx, task, token)
	if err == nil && kind == domain.BoxProxy {
		t, err = a.withBoxGrants(ctx, t.ID, t.StartedBy, t.Repo, t)
	}
	return kind, withPushRules(t, pushRules), err
}

// withPushRules is t as a proxy that judges no push rule must be given it when pushRules is unset.
func withPushRules(t domain.Task, pushRules bool) domain.Task {
	if !pushRules {
		return t.WithoutPushRules()
	}
	return t
}

func (a proxyAPI) recordBlocked(ctx context.Context, task domain.TaskID, kind domain.ProxyKind, h domain.BlockedHit) error {
	h.Task, h.Proxy = task, kind
	return a.svc.RecordBlocked(ctx, h) //nolint:wrapcheck // the web branches on the service's own errors
}

func (a proxyAPI) recordOutput(ctx context.Context, id domain.TaskID, d domain.OutputData) error {
	_, err := a.tasks.RecordOutput(ctx, id, d)
	return err //nolint:wrapcheck // the web branches on the service's own errors
}
