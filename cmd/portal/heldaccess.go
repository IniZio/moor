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

func (a proxyAPI) heldPolicy(ctx context.Context, key domain.TaskID, token string) (domain.Policy, error) {
	if _, err := a.held(ctx, key, token); err != nil {
		return domain.Policy{}, err
	}
	p, err := a.svc.HeldPolicy(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("held Box policy: %w", err)
	}
	return p.WithPreset(), nil
}

// heldValue refuses every credential to a held Box's proxy, which has no repository to scope one to.
func (a proxyAPI) heldValue(ctx context.Context, key domain.TaskID, token, credential string) (domain.CredentialValue, error) {
	if _, err := a.held(ctx, key, token); err != nil {
		return domain.CredentialValue{}, err
	}
	return domain.CredentialValue{}, fmt.Errorf("credential %q on a held Box's proxy: %w", credential, domain.ErrNotFound)
}

// heldBlocked logs a request a held Box's proxy refused: no task's Run page shows it.
func (a proxyAPI) heldBlocked(ctx context.Context, key domain.TaskID, token string, h domain.BlockedHit) error {
	b, err := a.held(ctx, key, token)
	if err == nil {
		a.log.Info("held Box request refused", "box", key, "owner", b.Owner, "machine", b.Host, "host", h.Host, "method", h.Method, "path", h.Path, "reason", h.Reason)
	}
	return err
}

// heldOutput logs a write of a held Box its forge accepted, which no task records.
func (a proxyAPI) heldOutput(ctx context.Context, key domain.TaskID, token string, d domain.OutputData) error {
	_, err := a.held(ctx, key, token)
	if err == nil {
		a.log.Info("held Box wrote to the forge", "box", key, "kind", d.Kind, "url", d.URL)
	}
	return err
}
