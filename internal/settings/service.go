package settings

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

type Service struct {
	store  Store
	parser Parser
	sealer Sealer
	clock  Clock
	minter Minter
}

func New(store Store, parser Parser, sealer Sealer, clock Clock, minter Minter) *Service {
	return &Service{store: store, parser: parser, sealer: sealer, clock: clock, minter: minter}
}

// Current is the newest version, or version 0 with InitialText before the first save. Its text leaves out the secret
// fields a version stored before secrets left the document holds, so it saves as it is.
func (s *Service) Current(ctx context.Context) (domain.SettingsVersion, error) {
	v, err := s.newest(ctx)
	if err != nil || v.N == 0 {
		return v, err
	}
	if parsed, err := s.parser.Read(v.Text); err == nil {
		v.Text = parsed.Text
	}
	return v, nil
}

// newest is the newest version as stored, or version 0 with InitialText before the first save.
func (s *Service) newest(ctx context.Context) (domain.SettingsVersion, error) {
	v, err := s.store.LatestSettings(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{Text: InitialText}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("load settings: %w", err)
	}
	return v, nil
}

// Check reports the problems of a document without saving it.
func (s *Service) Check(text string) []domain.SettingsProblem {
	_, err := s.parser.Parse(text)
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return invalid.Problems
	}
	return nil
}

// Stored is the text a Save of text stores, as the parser renders it, or the problems that refuse it. A failure of the
// parser that is no problem of the text is the error.
func (s *Service) Stored(text string) (string, []domain.SettingsProblem, error) {
	parsed, err := s.parser.Parse(text)
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		return "", invalid.Problems, nil
	case err != nil:
		return "", nil, fmt.Errorf("check settings: %w", err)
	}
	return parsed.Text, nil, nil
}

// Save stores the document as a new version. A document with a secret field is refused: secrets are set apart from it.
func (s *Service) Save(ctx context.Context, in domain.SettingsSave) (domain.SettingsSaved, error) {
	cur, err := s.newest(ctx)
	if err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N != in.Base {
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: cur.N}
	}
	parsed, err := s.parser.Parse(in.Text)
	if err != nil {
		return domain.SettingsSaved{}, fmt.Errorf("check settings: %w", err)
	}
	if cur.N > 0 && parsed.Text == cur.Text {
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	v, err := s.store.SaveSettings(ctx, domain.SettingsWrite{Base: in.Base, Text: parsed.Text, Note: in.Note, By: in.By, At: s.clock.Now()})
	if err != nil {
		return domain.SettingsSaved{}, s.staleOrErr(ctx, err)
	}
	return domain.SettingsSaved{Version: v, Dropped: parsed.Dropped}, nil
}

// SaveNewForm saves the newest version once more without the secret fields a version stored before secrets left the
// document holds, as by noting why, and gives the version saved. A newest version with none, or one another replica
// saved over first, gives version 0: the store's base check lets one of several starts save it.
func (s *Service) SaveNewForm(ctx context.Context, by domain.Person, note string) (domain.SettingsVersion, error) {
	cur, err := s.newest(ctx)
	if err != nil || cur.N == 0 {
		return domain.SettingsVersion{}, err
	}
	if _, err := s.parser.Parse(cur.Text); err == nil {
		return domain.SettingsVersion{}, nil
	}
	parsed, err := s.parser.Read(cur.Text)
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("read settings v%d: %w", cur.N, err)
	}
	v, err := s.store.SaveSettings(ctx, domain.SettingsWrite{Base: cur.N, Text: parsed.Text, Note: note, By: by, At: s.clock.Now()})
	if errors.Is(err, domain.ErrStaleSettings) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save settings: %w", err)
	}
	return v, nil
}

// Seed saves the document of an install, which may hold secrets themselves, as version 1 by by: each secret is sealed
// and stored apart, and the version holds none.
func (s *Service) Seed(ctx context.Context, text string, by domain.Person) (domain.SettingsVersion, error) {
	parsed, err := s.parser.Read(text)
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("check settings: %w", err)
	}
	sealed, err := s.seal(parsed.Secrets)
	if err != nil {
		return domain.SettingsVersion{}, err
	}
	v, err := s.store.SaveSettings(ctx, domain.SettingsWrite{Text: parsed.Text, By: by, At: s.clock.Now(), Secrets: sealed})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save settings: %w", err)
	}
	return v, nil
}

func (s *Service) seal(secrets []domain.NewSecret) ([]domain.SealedSecret, error) {
	now := s.clock.Now()
	out := make([]domain.SealedSecret, 0, len(secrets))
	for _, sec := range secrets {
		ciphertext, keyID, err := s.sealer.Seal([]byte(sec.Value))
		if err != nil {
			return nil, fmt.Errorf("seal the secret %q: %w", sec.Key, err)
		}
		out = append(out, domain.SealedSecret{Key: sec.Key, Ciphertext: ciphertext, KeyID: keyID, UpdatedAt: now})
	}
	return out, nil
}

// staleOrErr names the newest version when the store refused a stale base, so the person can reload.
func (s *Service) staleOrErr(ctx context.Context, err error) error {
	if !errors.Is(err, domain.ErrStaleSettings) {
		return err
	}
	cur, curErr := s.Current(ctx)
	if curErr != nil {
		return err
	}
	return &domain.StaleSettingsError{Newest: cur.N}
}
