package settings

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// YourKeys are the agent keys of the newest version, each with whether who stored their own value and when, then each
// other connection who stored a value of, which no model rule names any more. Never a value, and never anyone else's.
func (s *Service) YourKeys(ctx context.Context, who domain.Person) ([]domain.OwnKey, error) {
	_, parsed, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.store.PersonSecrets(ctx, who)
	if err != nil {
		return nil, fmt.Errorf("your keys: %w", err)
	}
	var out []domain.OwnKey
	for _, k := range parsed.Settings.AgentKeys() {
		out = append(out, domain.OwnKey{AgentKey: k, UpdatedAt: stored[k.Connection]})
		delete(stored, k.Connection)
	}
	var left []domain.OwnKey
	for conn, at := range stored {
		left = append(left, domain.OwnKey{AgentKey: domain.AgentKey{Connection: conn}, UpdatedAt: at})
	}
	slices.SortFunc(left, func(a, b domain.OwnKey) int { return strings.Compare(a.Connection, b.Connection) })
	return append(out, left...), nil
}

// CheckOwnKey refuses who a start by hand on harness, with a *domain.MissingKeyError, when the newest version's model
// rules give the harness an agent key who stored no value of.
func (s *Service) CheckOwnKey(ctx context.Context, who domain.Person, harness string) error {
	set, err := s.Newest(ctx)
	if err != nil {
		return err
	}
	key, ok := set.HarnessKey(harness)
	if !ok {
		return nil
	}
	stored, err := s.store.PersonSecrets(ctx, who)
	if err != nil {
		return fmt.Errorf("your keys: %w", err)
	}
	if _, ok := stored[key]; !ok {
		return &domain.MissingKeyError{Agent: harness, Key: key}
	}
	return nil
}

// SetYourKey seals and stores in.Person's own value of an agent key of the newest version. Any other connection is
// domain.ErrNotAgentKey.
func (s *Service) SetYourKey(ctx context.Context, in domain.OwnKeySet) error {
	set, err := s.Newest(ctx)
	if err != nil {
		return err
	}
	if _, ok := set.AgentKey(in.Connection); !ok {
		return fmt.Errorf("your key %q: %w", in.Connection, domain.ErrNotAgentKey)
	}
	sealed, err := s.seal([]domain.NewSecret{{Key: in.Connection, Value: in.Value}})
	if err != nil {
		return err
	}
	if err := s.store.SetPersonSecret(ctx, in.Person, sealed[0]); err != nil {
		return fmt.Errorf("store your key %q: %w", in.Connection, err)
	}
	return nil
}

// RemoveYourKey drops who's own value of the connection, domain.ErrNotFound when they stored none.
func (s *Service) RemoveYourKey(ctx context.Context, who domain.Person, connection string) error {
	if err := s.store.DeletePersonSecret(ctx, who, connection); err != nil {
		return fmt.Errorf("remove your key %q: %w", connection, err)
	}
	return nil
}
