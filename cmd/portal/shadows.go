package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// SaveShadow keeps what a measured task made on the shadow forge its Box egress proxy serves. Each save replaces the
// last, so any replica, and a restarted one, shows the newest, and none with less than the last is kept.
func (a proxyAPI) SaveShadow(ctx context.Context, id domain.TaskID, token string, sv domain.ShadowSaved) error {
	if err := a.shadowProxy(ctx, id, token); err != nil {
		return err
	}
	return a.db.SaveShadow(ctx, id, sv) //nolint:wrapcheck // the store names the task
}

// ShadowSaved is what the task's Box egress proxy last saved of its shadow forge, with its bundle.
func (a proxyAPI) ShadowSaved(ctx context.Context, id domain.TaskID, token string) (domain.ShadowSaved, error) {
	if err := a.shadowProxy(ctx, id, token); err != nil {
		return domain.ShadowSaved{}, err
	}
	return a.db.ShadowSaved(ctx, id) //nolint:wrapcheck // the store names the task
}

// shadowProxy refuses a token that is not the Box egress proxy's of a task a Try measures.
func (a proxyAPI) shadowProxy(ctx context.Context, id domain.TaskID, token string) error {
	kind, t, err := a.kind(ctx, id, token)
	if err != nil {
		return err
	}
	if kind != domain.BoxProxy || !t.Measured() {
		return fmt.Errorf("the %s proxy of task %s has no shadow forge: %w", kind, id, domain.ErrBadToken)
	}
	return nil
}

// ShadowMade is what the task made on its shadow forge, as its proxy last saved it.
func (a proxyAPI) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	return a.db.ShadowMade(ctx, id) //nolint:wrapcheck // the store names the task
}
