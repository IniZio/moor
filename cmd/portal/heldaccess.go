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
	if works {
		p, err = a.policyOf(ctx, domain.BoxProxy, withPushRules(t, pushRules))
	} else if p, err = a.svc.HeldPolicy(ctx); err == nil {
		p = p.WithPreset()
	}
	if err != nil {
		return domain.Policy{}, fmt.Errorf("held Box %s policy: %w", key, err)
	}
	p.Version, p.SpecVersion = b.HeldVersion(p.Version, works), b.HeldVersion(t.SpecVersion, works)
	return p, nil
}

// heldValue is a credential of the task working in the Box, as its own Box proxy is given it. With none working the
// Box has no repository to scope one to, and every credential is refused.
func (a proxyAPI) heldValue(ctx context.Context, key domain.TaskID, token, credential, repository string, pushRules bool) (domain.CredentialValue, error) {
	b, err := a.held(ctx, key, token)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	t, works, err := a.working(ctx, b)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	if !works {
		return domain.CredentialValue{}, fmt.Errorf("credential %q on a held Box's proxy: %w", credential, domain.ErrNotFound)
	}
	return a.valueOf(ctx, domain.BoxProxy, withPushRules(t, pushRules), credential, repository)
}

// heldBlocked records a request a held Box's proxy refused on the task working in it, or else only logs it.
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
	a.log.Info("held Box request refused", "box", key, "owner", b.Owner, "machine", b.Host, "host", h.Host, "method", h.Method, "path", h.Path, "reason", h.Reason)
	return nil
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

// kindFor is kind, with the task as withPushRules gives it.
func (a proxyAPI) kindFor(ctx context.Context, task domain.TaskID, token string, pushRules bool) (domain.ProxyKind, domain.Task, error) {
	kind, t, err := a.kind(ctx, task, token)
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
