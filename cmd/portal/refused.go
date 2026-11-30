package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// refusals gives a task's desk the requests its proxies refused, which only the task's own token reads.
type refusals struct {
	tokens tokens
	db     *store.Store
}

func newRefusals(cfg config, db *store.Store) refusals {
	return refusals{tokens: newTokens(cfg.secretKey), db: db}
}

// Refused reads the rows of both proxies, since a refusal inside a nested container reaches the Box proxy and the agent's
// own tools reach the desk proxy.
func (r refusals) Refused(ctx context.Context, id domain.TaskID, token string) ([]domain.BlockedRequest, error) {
	if !r.tokens.verifyTask(id, token) {
		return nil, domain.ErrBadToken
	}
	list, err := r.db.BlockedRequests(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read the refused requests of %s: %w", id, err)
	}
	return list, nil
}
