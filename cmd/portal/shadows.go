package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// SaveShadow keeps what a measured task made on the shadow forge its Box egress proxy serves. Each save replaces the
// last, so any replica, and a restarted one, shows the newest.
func (a proxyAPI) SaveShadow(ctx context.Context, id domain.TaskID, token string, m domain.ShadowMade) error {
	kind, t, err := a.kind(ctx, id, token)
	if err != nil {
		return err
	}
	if kind != domain.BoxProxy || !t.Measured() {
		return fmt.Errorf("the %s proxy of task %s has no shadow forge: %w", kind, id, domain.ErrBadToken)
	}
	return a.db.SaveShadowMade(ctx, id, m) //nolint:wrapcheck // the store names the task
}

// ShadowMade is what the task made on its shadow forge, as its proxy last saved it.
func (a proxyAPI) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	return a.db.ShadowMade(ctx, id) //nolint:wrapcheck // the store names the task
}
