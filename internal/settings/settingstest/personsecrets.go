package settingstest

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func (m *Memory) SetPersonSecret(_ context.Context, person domain.Person, s domain.SealedSecret) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.own[person] == nil {
		m.own[person] = map[string]domain.SealedSecret{}
	}
	s.Ciphertext = slices.Clone(s.Ciphertext)
	s.UpdatedAt = s.UpdatedAt.UTC()
	m.own[person][s.Key] = s
	m.gen++
	return nil
}

func (m *Memory) PersonSecret(_ context.Context, person domain.Person, connection string) (domain.SealedSecret, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.own[person][connection]
	if !ok {
		return domain.SealedSecret{}, fmt.Errorf("a person's secret of %q: %w", connection, domain.ErrNotFound)
	}
	s.Ciphertext = slices.Clone(s.Ciphertext)
	return s, nil
}

func (m *Memory) PersonSecrets(_ context.Context, person domain.Person) (map[string]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]time.Time{}
	for conn, s := range m.own[person] {
		out[conn] = s.UpdatedAt
	}
	return out, nil
}

func (m *Memory) DeletePersonSecret(_ context.Context, person domain.Person, connection string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.own[person][connection]; !ok {
		return fmt.Errorf("a person's secret of %q: %w", connection, domain.ErrNotFound)
	}
	delete(m.own[person], connection)
	m.gen++
	return nil
}
