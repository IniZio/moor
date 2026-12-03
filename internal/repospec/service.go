// Package repospec keeps the repository specs: one YAML document per repository, versioned, edited on the
// Repositories screen. The text is kept as typed; a spec holds no secret value.
package repospec

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// Store is the calls the service makes on the stored versions of a repository's spec.
type Store interface {
	LatestRepoSpec(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error)
	RepoSpecVersions(ctx context.Context, repo domain.Repo) ([]domain.SettingsVersion, error)
	SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error)
}

// Parser checks a document as typed. It returns an *domain.InvalidSettingsError for a document with problems.
type Parser interface {
	Parse(text string) (domain.RepoSpec, error)
}

type Clock interface{ Now() time.Time }

type Service struct {
	store  Store
	parser Parser
	clock  Clock
}

func New(store Store, parser Parser, clock Clock) *Service {
	return &Service{store: store, parser: parser, clock: clock}
}

// Current is the newest version of the repository's spec, or version 0 with no text before the first save.
func (s *Service) Current(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error) {
	v, err := s.store.LatestRepoSpec(ctx, repo)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("load repo spec: %w", err)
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

// Save stores the document as a new version, refusing a base that is not the newest version.
func (s *Service) Save(ctx context.Context, in domain.RepoSpecSave) (domain.SettingsSaved, error) {
	cur, err := s.Current(ctx, in.Repo)
	if err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N != in.Base {
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: cur.N}
	}
	if _, err := s.parser.Parse(in.Text); err != nil {
		return domain.SettingsSaved{}, fmt.Errorf("check repo spec: %w", err)
	}
	if cur.N > 0 && in.Text == cur.Text {
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	v, err := s.store.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: in.Repo, Base: in.Base, Text: in.Text, Note: in.Note, By: in.By, At: s.clock.Now()})
	if errors.Is(err, domain.ErrStaleSettings) {
		newest, curErr := s.Current(ctx, in.Repo)
		if curErr == nil {
			return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: newest.N}
		}
	}
	if err != nil {
		return domain.SettingsSaved{}, fmt.Errorf("save repo spec: %w", err)
	}
	return domain.SettingsSaved{Version: v}, nil
}

// History lists every version, newest first, each with its diff against the one before.
func (s *Service) History(ctx context.Context, repo domain.Repo) ([]domain.SettingsEntry, error) {
	versions, err := s.store.RepoSpecVersions(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("list repo spec versions: %w", err)
	}
	out := make([]domain.SettingsEntry, len(versions))
	for i, v := range versions {
		before := ""
		if i+1 < len(versions) {
			before = versions[i+1].Text
		}
		out[i] = domain.SettingsEntry{SettingsVersion: v, Diff: settings.Diff(before, v.Text)}
	}
	return out, nil
}
