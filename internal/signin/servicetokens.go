package signin

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ServiceStore keeps service tokens by the SHA-256 of their value.
type ServiceStore interface {
	AddServiceToken(ctx context.Context, t domain.ServiceToken, hash []byte) error
	ServiceTokens(ctx context.Context) ([]domain.ServiceToken, error)
	DropServiceToken(ctx context.Context, name string) error
	ServiceTokenName(ctx context.Context, hash []byte) (string, error)
}

// ServiceTokens lets automation in with no person: each token names a service, whose identity is service:<name>.
type ServiceTokens struct {
	store ServiceStore
	now   func() time.Time
}

func NewServiceTokens(store ServiceStore, now func() time.Time) *ServiceTokens {
	return &ServiceTokens{store: store, now: now}
}

// Create makes a token named name and gives its value, the only time anyone sees it.
func (s *ServiceTokens) Create(ctx context.Context, name string, by domain.Person) (string, error) {
	if err := domain.ServiceName(name); err != nil {
		return "", fmt.Errorf("create service token %q: %w", name, err)
	}
	value := domain.ServiceTokenPrefix + random()
	if err := s.store.AddServiceToken(ctx, domain.ServiceToken{Name: name, CreatedBy: by, CreatedAt: s.now()}, hash(value)); err != nil {
		return "", fmt.Errorf("create service token %s: %w", name, err)
	}
	return value, nil
}

func (s *ServiceTokens) List(ctx context.Context) ([]domain.ServiceToken, error) {
	list, err := s.store.ServiceTokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("list service tokens: %w", err)
	}
	return list, nil
}

func (s *ServiceTokens) Revoke(ctx context.Context, name string) error {
	if err := s.store.DropServiceToken(ctx, name); err != nil {
		return fmt.Errorf("revoke service token %s: %w", name, err)
	}
	return nil
}

// Resolve gives the name of the service a token value belongs to, and domain.ErrNotFound for none.
func (s *ServiceTokens) Resolve(ctx context.Context, value string) (string, error) {
	name, err := s.store.ServiceTokenName(ctx, hash(value))
	if err != nil {
		return "", fmt.Errorf("resolve a service token: %w", err)
	}
	return name, nil
}
