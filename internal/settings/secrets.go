package settings

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// Secrets is every secret the newest version names, in its order, then every other one with a value stored, by key:
// each with who stored its value and when, never the value. Needed marks the ones a rule of the newest version gets
// no value without.
func (s *Service) Secrets(ctx context.Context) ([]domain.SecretChip, error) {
	_, parsed, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.store.OrgSecrets(ctx)
	if err != nil {
		return nil, fmt.Errorf("stored secrets: %w", err)
	}
	var out []domain.SecretChip
	for _, n := range parsed.Settings.SecretKeys() {
		chip := domain.SecretChip{Name: n.Key}
		if i := slices.IndexFunc(stored, func(st domain.SecretChip) bool { return st.Name == n.Key }); i >= 0 {
			chip = stored[i]
		}
		chip.Needed = n.Needed
		chip.Hosts = hostsOf(parsed.Settings, n.Key)
		out = append(out, chip)
	}
	for _, st := range stored {
		if !slices.ContainsFunc(out, func(c domain.SecretChip) bool { return c.Name == st.Name }) {
			out = append(out, st)
		}
	}
	return out, nil
}

// hostsOf are the hosts of the first rule whose credential's value is key, none for an App's keys.
func hostsOf(s domain.Settings, key string) []domain.HostPort {
	for _, r := range s.Rules {
		if r.Credential != "" && domain.SecretKey(r.Credential, domain.FieldValue) == key {
			return r.Hosts
		}
	}
	return nil
}

// SetSecret seals and stores the value of the secret in.Name, a key from domain.SecretKey, which no document need name
// yet. A name of another form is domain.ErrBadSettings. No version of the settings is saved.
func (s *Service) SetSecret(ctx context.Context, in domain.OrgSecretSet) error {
	if _, err := domain.ParseSecretKey(in.Name); err != nil {
		return fmt.Errorf("set secret: %w", err)
	}
	sealed, err := s.seal([]domain.NewSecret{{Key: in.Name, Value: in.Value}})
	if err != nil {
		return err
	}
	if err := s.store.SetOrgSecret(ctx, sealed[0], in.By); err != nil {
		return fmt.Errorf("store the secret %q: %w", in.Name, err)
	}
	return nil
}

// OrgSecret is the opened value of the organisation secret key, a key from domain.SecretKey, and domain.ErrNotFound
// when none is stored.
func (s *Service) OrgSecret(ctx context.Context, key string) (string, error) {
	v, err := s.open(ctx, key)
	return string(v), err
}

// RemoveSecret drops the stored value of the secret in.Name: domain.ErrNotFound when none is stored. No version of the
// settings is saved, and a rule that names it gets no value from then on.
func (s *Service) RemoveSecret(ctx context.Context, in domain.OrgSecretSet) error {
	if err := s.store.DeleteOrgSecret(ctx, in.Name); err != nil {
		return fmt.Errorf("delete the secret %q: %w", in.Name, err)
	}
	return nil
}
