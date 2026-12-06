package settings

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// Secrets is every secret the newest version names, by key, each with who stored its value and when, never the value.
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
	for _, c := range parsed.Settings.Credentials {
		for _, f := range c.Fields() {
			chip := domain.SecretChip{Name: domain.SecretKey(c.Name, f.Field)}
			if i := slices.IndexFunc(stored, func(st domain.SecretChip) bool { return st.Name == chip.Name }); i >= 0 {
				chip = stored[i]
			}
			out = append(out, chip)
		}
	}
	return out, nil
}

// SetSecret seals and stores the value of a secret the newest version names, saving that version again with the secret
// set and a note of the set. A secret the settings do not name is domain.ErrNotFound.
func (s *Service) SetSecret(ctx context.Context, in domain.OrgSecretSet) (domain.SettingsVersion, error) {
	chip, err := s.secret(ctx, in.Name)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	sealed, err := s.seal([]domain.NewSecret{{Key: in.Name, Value: in.Value}})
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	verb := "set"
	if chip.Set() {
		verb = "replaced"
	}
	return s.writeSecret(ctx, in, domain.SecretSet, sealed, verb)
}

// RemoveSecret drops the stored value of a secret, saving the newest version again with the secret not set and a note
// of the removal. A secret with no value stored is domain.ErrNotFound.
func (s *Service) RemoveSecret(ctx context.Context, in domain.OrgSecretSet) (domain.SettingsVersion, error) {
	chip, err := s.secret(ctx, in.Name)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	if !chip.Set() {
		return domain.SettingsVersion{}, fmt.Errorf("secret %q has no value: %w", in.Name, domain.ErrNotFound)
	}
	return s.writeSecret(ctx, in, domain.SecretNotSet, nil, "removed")
}

// secret is the chip of the secret name, when the newest version names it.
func (s *Service) secret(ctx context.Context, name string) (domain.SecretChip, error) {
	chips, err := s.Secrets(ctx)
	if err != nil {
		return domain.SecretChip{}, err
	}
	i := slices.IndexFunc(chips, func(c domain.SecretChip) bool { return c.Name == name })
	if i < 0 {
		return domain.SecretChip{}, fmt.Errorf("the settings name no secret %q: %w", name, domain.ErrNotFound)
	}
	return chips[i], nil
}

// writeSecret saves the newest version with the secret's state, in one write with its sealed value, so the store keeps
// the secrets the new text says are set and drops the rest.
func (s *Service) writeSecret(ctx context.Context, in domain.OrgSecretSet, state domain.SecretState, sealed []domain.SealedSecret, verb string) (domain.SettingsVersion, error) {
	cur, err := s.Current(ctx)
	if err != nil {
		return cur, err
	}
	text, err := s.parser.SetSecretState(cur.Text, in.Name, state)
	if err != nil {
		return cur, fmt.Errorf("write the state of %q: %w", in.Name, err)
	}
	parsed, err := s.parser.Parse(text)
	if err != nil {
		return cur, fmt.Errorf("read settings with %q %s: %w", in.Name, state, err)
	}
	v, err := s.store.SaveSettings(ctx, domain.SettingsWrite{
		Base: cur.N, Text: parsed.Text, Note: verb + " the secret of " + in.Name, By: in.By, At: s.clock.Now(),
		Keep: parsed.Settings.SecretKeys(), Secrets: sealed,
	})
	if err != nil {
		return cur, s.staleOrErr(ctx, err)
	}
	return v, nil
}
