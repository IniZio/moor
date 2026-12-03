// Package repospec keeps the repository specs: one YAML document per repository, versioned, edited on the
// Repositories screen. The text is kept as typed; a spec holds no secret value.
package repospec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// Store is the calls the service makes on the stored versions of a repository's spec.
type Store interface {
	LatestRepoSpec(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error)
	RepoSpecVersions(ctx context.Context, repo domain.Repo) ([]domain.SettingsVersion, error)
	SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error)
	DecideBlocked(ctx context.Context, id domain.BlockedID, d domain.Decision, by string, at time.Time) error
}

// Org reads the newest org settings, which a spec adds to and may not overlap as domain.Settings.RepoSpecRefusals says.
type Org interface {
	Newest(ctx context.Context) (domain.Settings, error)
}

// Parser checks a document as typed. It returns an *domain.InvalidSettingsError for a document with problems.
type Parser interface {
	Parse(text string) (domain.RepoSpec, error)
	// AllowHost is the document with entry, or * for reads, allowed on host.
	AllowHost(text string, host domain.HostPort, entry string) (string, error)
}

type Clock interface{ Now() time.Time }

type Service struct {
	store  Store
	parser Parser
	clock  Clock
	org    Org
	portal domain.HostPattern
}

// New keeps specs in store. portal is the portal's host, which no spec may name.
func New(store Store, parser Parser, clock Clock, org Org, portal domain.HostPattern) *Service {
	return &Service{store: store, parser: parser, clock: clock, org: org, portal: portal}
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

// Check reports the problems of a document without saving it: what the parser finds, then the hosts it may not name
// under the newest org settings, each on the first line that names it.
func (s *Service) Check(ctx context.Context, text string) ([]domain.SettingsProblem, error) {
	err := s.check(ctx, text)
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return invalid.Problems, nil
	}
	return nil, err
}

func (s *Service) check(ctx context.Context, text string) error {
	spec, err := s.parser.Parse(text)
	if err != nil {
		return fmt.Errorf("check repo spec: %w", err)
	}
	org, err := s.org.Newest(ctx)
	if err != nil {
		return fmt.Errorf("check repo spec: %w", err)
	}
	var problems []domain.SettingsProblem
	for _, r := range org.RepoSpecRefusals(spec, s.portal) {
		problems = append(problems, domain.SettingsProblem{Line: lineOf(text, string(r.Host)), Message: r.Message})
	}
	if len(problems) > 0 {
		return &domain.InvalidSettingsError{Problems: problems}
	}
	return nil
}

// lineOf is the first line, from 1, that holds host, or 0.
func lineOf(text, host string) int {
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, host) {
			return i + 1
		}
	}
	return 0
}

// Spec is the newest version of the repository's spec, parsed, and the version; version 0 and an empty spec before
// the first save.
func (s *Service) Spec(ctx context.Context, repo domain.Repo) (domain.RepoSpec, domain.SettingsVersion, error) {
	v, err := s.Current(ctx, repo)
	if err != nil {
		return domain.RepoSpec{}, v, err
	}
	spec, err := s.parser.Parse(v.Text)
	if err != nil {
		return domain.RepoSpec{}, v, fmt.Errorf("read repo spec of %s v%d: %w", repo.Key(), v.N, err)
	}
	return spec, v, nil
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
	if err := s.check(ctx, in.Text); err != nil {
		return domain.SettingsSaved{}, err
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

// AllowBlocked adds the blocked request to the spec of its task's repository as a new version noting the task, and
// marks the row allowed for the repository. A request an org rule covers, or one an ask entry held, is refused with
// domain.ErrRefused: the spec could not widen it.
func (s *Service) AllowBlocked(ctx context.Context, task domain.TaskID, id domain.BlockedID, by domain.Person) (domain.RepoSpecAllow, error) {
	b, err := s.allowable(ctx, task, id)
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	t, err := s.store.Load(ctx, task)
	if err != nil {
		return domain.RepoSpecAllow{}, fmt.Errorf("task %s: %w", task, err)
	}
	cur, err := s.Current(ctx, t.Repo)
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	host := domain.HostPort{Host: domain.HostPattern(b.Host), Port: b.Port}
	text, err := s.parser.AllowHost(cur.Text, host, b.Entry)
	if err != nil {
		return domain.RepoSpecAllow{}, fmt.Errorf("allow %s in the repo spec: %w", b.Request(), err)
	}
	note := fmt.Sprintf("Allow, This repository on blocked request %s of task #%s", b.Request(), task)
	saved, err := s.Save(ctx, domain.RepoSpecSave{Repo: t.Repo, SettingsSave: domain.SettingsSave{Base: cur.N, Text: text, Note: note, By: by}})
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	if err := s.store.DecideBlocked(ctx, id, domain.AllowedRepo, string(by), s.clock.Now()); err != nil {
		return domain.RepoSpecAllow{}, fmt.Errorf("decide blocked request %d: %w", id, err)
	}
	return domain.RepoSpecAllow{Repo: t.Repo, Host: host, Version: saved.Version.N}, nil
}

// allowable is the blocked row of id on task when a repo spec can allow it.
func (s *Service) allowable(ctx context.Context, task domain.TaskID, id domain.BlockedID) (domain.BlockedRequest, error) {
	b, err := s.store.BlockedRequest(ctx, id)
	if err == nil && b.Task != task {
		err = domain.ErrNotFound
	}
	if err != nil {
		return b, fmt.Errorf("blocked request %d of task %s: %w", id, task, err)
	}
	org, err := s.org.Newest(ctx)
	if err != nil {
		return b, fmt.Errorf("allow for the repository: %w", err)
	}
	if !b.Allowable() || b.Reason == domain.DenyAsk || org.Covers(b.Host, b.Port) {
		return b, fmt.Errorf("blocked request %s for the repository: %w", b.Request(), domain.ErrRefused)
	}
	return b, nil
}
