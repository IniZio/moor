// Package repospec keeps the repository specs: one YAML document per repository, versioned, edited on the
// Repositories screen. The text is kept as typed; a spec holds no secret value.
package repospec

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	WriteRepoSecret(ctx context.Context, w domain.RepoSecretWrite) (domain.SettingsVersion, error)
	RepoSecret(ctx context.Context, repo domain.Repo, name string) (domain.SealedSecret, error)
	RepoSecrets(ctx context.Context, repo domain.Repo) ([]domain.RepoSecretChip, error)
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
	sealer settings.Sealer
	portal domain.HostPattern
}

// New keeps specs in store, and the values of their secrets sealed by sealer. portal is the portal's host, which no
// spec may name.
func New(store Store, parser Parser, clock Clock, org Org, sealer settings.Sealer, portal domain.HostPattern) *Service {
	return &Service{store: store, parser: parser, clock: clock, org: org, sealer: sealer, portal: portal}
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
	_, err := s.check(ctx, text)
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		return invalid.Problems, nil
	}
	return nil, err
}

func (s *Service) check(ctx context.Context, text string) (domain.RepoSpec, error) {
	spec, err := s.parser.Parse(text)
	if err != nil {
		return spec, fmt.Errorf("check repo spec: %w", err)
	}
	org, err := s.org.Newest(ctx)
	if err != nil {
		return spec, fmt.Errorf("check repo spec: %w", err)
	}
	var problems []domain.SettingsProblem
	for _, r := range org.RepoSpecRefusals(spec, s.portal) {
		problems = append(problems, domain.SettingsProblem{Line: lineOf(text, string(r.Host)), Message: r.Message})
	}
	if len(problems) > 0 {
		return spec, &domain.InvalidSettingsError{Problems: problems}
	}
	return spec, nil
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
	spec, err := s.check(ctx, in.Text)
	if err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N > 0 && in.Text == cur.Text {
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	v, err := s.store.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: in.Repo, Base: in.Base, Text: in.Text, Note: in.Note, By: in.By, At: s.clock.Now(), Keep: spec.SecretNames()})
	if err != nil {
		return domain.SettingsSaved{}, s.staleOrErr(ctx, in.Repo, fmt.Errorf("save repo spec: %w", err))
	}
	return domain.SettingsSaved{Version: v}, nil
}

// staleOrErr names the newest version when the store refused a stale base, so the person can reload.
func (s *Service) staleOrErr(ctx context.Context, repo domain.Repo, err error) error {
	if !errors.Is(err, domain.ErrStaleSettings) {
		return err
	}
	newest, curErr := s.Current(ctx, repo)
	if curErr != nil {
		return err
	}
	return &domain.StaleSettingsError{Newest: newest.N}
}

// Secrets is the state of each secrets block of the newest version, in the document's order. No value is in it.
func (s *Service) Secrets(ctx context.Context, repo domain.Repo) ([]domain.RepoSecretChip, error) {
	spec, _, err := s.Spec(ctx, repo)
	if err != nil {
		return nil, err
	}
	stored, err := s.store.RepoSecrets(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("stored secrets: %w", err)
	}
	out := make([]domain.RepoSecretChip, len(spec.Secrets))
	for i, name := range spec.SecretNames() {
		out[i] = domain.RepoSecretChip{Name: name}
		if j := slices.IndexFunc(stored, func(c domain.RepoSecretChip) bool { return c.Name == name }); j >= 0 {
			out[i] = stored[j]
		}
	}
	return out, nil
}

// SetSecret seals and stores the value of a secrets block the newest version names, saving that version's text again
// with a note of who set it. A block the spec does not name is domain.ErrNotFound.
func (s *Service) SetSecret(ctx context.Context, in domain.RepoSecretSet) (domain.SettingsVersion, error) {
	chip, cur, err := s.secret(ctx, in)
	if err != nil {
		return cur, err
	}
	sealed, keyID, err := s.sealer.Seal([]byte(in.Value))
	if err != nil {
		return cur, fmt.Errorf("seal the secret %q: %w", in.Name, err)
	}
	verb := "set"
	if chip.Stored() {
		verb = "replaced"
	}
	sec := &domain.SealedSecret{Key: in.Name, Ciphertext: sealed, KeyID: keyID, UpdatedAt: s.clock.Now()}
	return s.write(ctx, in, cur, sec, verb)
}

// RemoveSecret drops the stored value of a secrets block, saving the newest version's text again with a note of who
// removed it. A block with no value stored is domain.ErrNotFound.
func (s *Service) RemoveSecret(ctx context.Context, in domain.RepoSecretSet) (domain.SettingsVersion, error) {
	chip, cur, err := s.secret(ctx, in)
	if err != nil {
		return cur, err
	}
	if !chip.Stored() {
		return cur, fmt.Errorf("secret %q of %s has no value: %w", in.Name, in.Repo.Key(), domain.ErrNotFound)
	}
	return s.write(ctx, in, cur, nil, "removed")
}

// secret is the chip of the block in.Name and the newest version, when that version names the block.
func (s *Service) secret(ctx context.Context, in domain.RepoSecretSet) (domain.RepoSecretChip, domain.SettingsVersion, error) {
	cur, err := s.Current(ctx, in.Repo)
	if err != nil {
		return domain.RepoSecretChip{}, cur, err
	}
	chips, err := s.Secrets(ctx, in.Repo)
	if err != nil {
		return domain.RepoSecretChip{}, cur, err
	}
	i := slices.IndexFunc(chips, func(c domain.RepoSecretChip) bool { return c.Name == in.Name })
	if i < 0 {
		return domain.RepoSecretChip{}, cur, fmt.Errorf("the spec of %s has no secret %q: %w", in.Repo.Key(), in.Name, domain.ErrNotFound)
	}
	return chips[i], cur, nil
}

func (s *Service) write(ctx context.Context, in domain.RepoSecretSet, cur domain.SettingsVersion, sec *domain.SealedSecret, verb string) (domain.SettingsVersion, error) {
	v, err := s.store.WriteRepoSecret(ctx, domain.RepoSecretWrite{
		Repo: in.Repo, Base: cur.N, Text: cur.Text, Name: in.Name, Sealed: sec,
		Note: fmt.Sprintf("%s %s the secret of %s", in.By, verb, in.Name), By: in.By, At: s.clock.Now(),
	})
	if err != nil {
		return v, s.staleOrErr(ctx, in.Repo, err)
	}
	return v, nil
}

// Merge adds the newest spec of repo to p, the org policy of its task's Box egress proxy, with each secrets block
// that has a value stored set. It also gives the version merged.
func (s *Service) Merge(ctx context.Context, p domain.Policy, repo domain.Repo) (domain.Policy, domain.SettingsVersion, error) {
	spec, v, err := s.Spec(ctx, repo)
	if err != nil {
		return p, v, err
	}
	stored, err := s.store.RepoSecrets(ctx, repo)
	if err != nil {
		return p, v, fmt.Errorf("stored secrets: %w", err)
	}
	names := make([]string, len(stored))
	for i, c := range stored {
		names[i] = c.Name
	}
	return p.WithRepoSpec(spec, v.N, names), v, nil
}

// Value is the stored value of a repo spec credential, for the Box egress proxy whose org policy is p, only when the
// merged policy gives it: the block is in the newest spec, no org rule covers its hosts, and a value is stored.
func (s *Service) Value(ctx context.Context, p domain.Policy, repo domain.Repo, credential string) (domain.CredentialValue, error) {
	name, ok := domain.RepoSecretOf(credential)
	merged, _, err := s.Merge(ctx, p, repo)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	if !ok || !merged.Gives(credential) {
		return domain.CredentialValue{}, fmt.Errorf("credential %q of %s: %w", credential, repo.Key(), domain.ErrNotFound)
	}
	sealed, err := s.store.RepoSecret(ctx, repo, name)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("credential %q: %w", credential, err)
	}
	plain, err := s.sealer.Open(sealed.Ciphertext, sealed.KeyID)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("open the secret %q of %s: %w", name, repo.Key(), err)
	}
	return domain.CredentialValue{Value: string(plain)}, nil
}

// Reads are the repositories the newest spec of repo adds to its tasks' read set.
func (s *Service) Reads(ctx context.Context, repo domain.Repo) ([]domain.Repo, error) {
	spec, _, err := s.Spec(ctx, repo)
	return spec.Read, err
}

// DiffFrom is the change from version base of the repository's spec, empty before the first save, to text.
func (s *Service) DiffFrom(ctx context.Context, repo domain.Repo, base int, text string) ([]domain.DiffLine, error) {
	before := ""
	if base > 0 {
		versions, err := s.store.RepoSpecVersions(ctx, repo)
		if err != nil {
			return nil, fmt.Errorf("list repo spec versions: %w", err)
		}
		i := slices.IndexFunc(versions, func(v domain.SettingsVersion) bool { return v.N == base })
		if i < 0 {
			return nil, fmt.Errorf("repo spec v%d of %s: %w", base, repo.Key(), domain.ErrNotFound)
		}
		before = versions[i].Text
	}
	return settings.Diff(before, text), nil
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
