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
	LatestRepoSpec(ctx context.Context, sr domain.SettingsRepo) (domain.SettingsVersion, error)
	RepoSpecVersions(ctx context.Context, sr domain.SettingsRepo) ([]domain.SettingsVersion, error)
	SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error)
	DeleteRepoSpec(ctx context.Context, repo domain.Repo) (bool, error)
	SetRepoSecret(ctx context.Context, repo domain.Repo, sec domain.SealedSecret, by domain.Person) error
	DeleteRepoSecret(ctx context.Context, repo domain.Repo, name string) error
	RepoSecret(ctx context.Context, sr domain.SettingsRepo, name string) (domain.SealedSecret, error)
	RepoSecrets(ctx context.Context, sr domain.SettingsRepo) ([]domain.SecretChip, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error)
	SettleBlocked(ctx context.Context, in domain.BlockedScope, d domain.Decision, by string, at time.Time) (int, error)
}

// Org reads the newest org settings, which a spec adds to and may not overlap as domain.Settings.RepoSpecRefusals says.
type Org interface {
	Newest(ctx context.Context) (domain.Settings, error)
}

// Parser checks a document as typed. It returns an *domain.InvalidSettingsError for a document with problems. Parse
// checks one being saved, which may not say secret: stored. Read reads a stored one, which may, and gives its text
// without it.
type Parser interface {
	Parse(text string) (domain.RepoSpec, error)
	Read(text string) (domain.RepoSpec, string, error)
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
	saved  func(domain.Repo)
}

// OnSaved calls fn after each save of a new version of a repository's spec. Set it before the service takes calls.
func (s *Service) OnSaved(fn func(domain.Repo)) { s.saved = fn }

// New keeps specs in store, and the values of their secrets sealed by sealer. portal is the portal's host, which no
// spec may name.
func New(store Store, parser Parser, clock Clock, org Org, sealer settings.Sealer, portal domain.HostPattern) *Service {
	return &Service{store: store, parser: parser, clock: clock, org: org, sealer: sealer, portal: portal}
}

// Current is the newest version of the settings repository's spec, or version 0 with no text before the first save or
// with no settings repository. Its text leaves out the secret key a version stored before secrets left the document
// holds, so it saves as it is.
func (s *Service) Current(ctx context.Context, sr domain.SettingsRepo) (domain.SettingsVersion, error) {
	v, err := s.newest(ctx, sr)
	if err != nil {
		return v, err
	}
	if _, text, err := s.parser.Read(v.Text); err == nil {
		v.Text = text
	}
	return v, nil
}

func (s *Service) newest(ctx context.Context, sr domain.SettingsRepo) (domain.SettingsVersion, error) {
	v, err := s.store.LatestRepoSpec(ctx, sr)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("load repo spec: %w", err)
	}
	return v, nil
}

// SaveNewForm saves the newest version of the repository's spec once more without the secret key a version stored
// before secrets left the document holds, as by noting why, and gives the version saved. A newest version with none,
// or one another replica saved over first, gives version 0: the store's base check lets one of several starts save it.
func (s *Service) SaveNewForm(ctx context.Context, sr domain.SettingsRepo, by domain.Person, note string) (domain.SettingsVersion, error) {
	cur, err := s.newest(ctx, sr)
	if err != nil || cur.N == 0 {
		return domain.SettingsVersion{}, err
	}
	if _, err := s.parser.Parse(cur.Text); err == nil {
		return domain.SettingsVersion{}, nil
	}
	repo, _ := sr.Repo()
	_, text, err := s.parser.Read(cur.Text)
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("read repo spec of %s v%d: %w", repo.Key(), cur.N, err)
	}
	v, err := s.store.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: repo, Base: cur.N, Text: text, Note: note, By: by, At: s.clock.Now()})
	if errors.Is(err, domain.ErrStaleSettings) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save repo spec of %s: %w", repo.Key(), err)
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

// Spec is the newest version of the settings repository's spec, parsed, and the version; version 0 and an empty spec
// before the first save or with no settings repository.
func (s *Service) Spec(ctx context.Context, sr domain.SettingsRepo) (domain.RepoSpec, domain.SettingsVersion, error) {
	v, err := s.newest(ctx, sr)
	if err != nil {
		return domain.RepoSpec{}, v, err
	}
	spec, _, err := s.parser.Read(v.Text)
	if err != nil {
		repo, _ := sr.Repo()
		return domain.RepoSpec{}, v, fmt.Errorf("read repo spec of %s v%d: %w", repo.Key(), v.N, err)
	}
	return spec, v, nil
}

// PromptForge is the GitHub access the newest version of the repository's spec gives the prompts started there, and its
// version; no grants, and version 0, before the first save.
func (s *Service) PromptForge(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
	spec, v, err := s.Spec(ctx, domain.RepoSettings(repo))
	if err != nil {
		return nil, 0, err
	}
	return spec.Prompts.Forge, v.N, nil
}

// Save stores the document as a new version, refusing a base that is not the newest version.
func (s *Service) Save(ctx context.Context, in domain.RepoSpecSave) (domain.SettingsSaved, error) {
	sr := domain.RepoSettings(in.Repo)
	cur, err := s.newest(ctx, sr)
	if err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N != in.Base {
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: cur.N}
	}
	if _, err := s.check(ctx, in.Text); err != nil {
		return domain.SettingsSaved{}, err
	}
	if cur.N > 0 && in.Text == cur.Text {
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	v, err := s.store.SaveRepoSpec(ctx, domain.RepoSpecWrite{Repo: in.Repo, Base: in.Base, Text: in.Text, Note: in.Note, By: in.By, At: s.clock.Now()})
	if err != nil {
		return domain.SettingsSaved{}, s.staleOrErr(ctx, sr, fmt.Errorf("save repo spec: %w", err))
	}
	if s.saved != nil {
		s.saved(in.Repo)
	}
	return domain.SettingsSaved{Version: v}, nil
}

// Remove drops every version of the repository's spec and its stored secret values: domain.ErrNotFound when it has
// no spec. The repository's tasks are not touched.
func (s *Service) Remove(ctx context.Context, repo domain.Repo) error {
	had, err := s.store.DeleteRepoSpec(ctx, repo)
	if err != nil {
		return err //nolint:wrapcheck // the store names the repository
	}
	if !had {
		return fmt.Errorf("repo spec of %s: %w", repo.Key(), domain.ErrNotFound)
	}
	return nil
}

// staleOrErr names the newest version when the store refused a stale base, so the person can reload.
func (s *Service) staleOrErr(ctx context.Context, sr domain.SettingsRepo, err error) error {
	if !errors.Is(err, domain.ErrStaleSettings) {
		return err
	}
	newest, curErr := s.Current(ctx, sr)
	if curErr != nil {
		return err
	}
	return &domain.StaleSettingsError{Newest: newest.N}
}

// Secrets is the state of each secrets block of the newest version, in the document's order, then of each other secret
// of the settings repository with a value stored. No value is in it.
func (s *Service) Secrets(ctx context.Context, sr domain.SettingsRepo) ([]domain.SecretChip, error) {
	spec, _, err := s.Spec(ctx, sr)
	if err != nil {
		return nil, err
	}
	stored, err := s.store.RepoSecrets(ctx, sr)
	if err != nil {
		return nil, fmt.Errorf("stored secrets: %w", err)
	}
	out := make([]domain.SecretChip, len(spec.Secrets))
	for i, name := range spec.SecretNames() {
		out[i] = domain.SecretChip{Name: name}
		if j := slices.IndexFunc(stored, func(c domain.SecretChip) bool { return c.Name == name }); j >= 0 {
			out[i] = stored[j]
		}
		out[i].Needed, out[i].Hosts = true, spec.Secrets[i].Hosts
	}
	for _, c := range stored {
		if !slices.ContainsFunc(out, func(o domain.SecretChip) bool { return o.Name == c.Name }) {
			out = append(out, c)
		}
	}
	return out, nil
}

// SetSecret seals and stores the value of the repository's secret in.Name, which no spec need name yet. A name that is
// not a block's name is domain.ErrBadSettings. No version of the spec is saved.
func (s *Service) SetSecret(ctx context.Context, in domain.RepoSecretSet) error {
	if _, err := domain.ParseName(in.Name); err != nil {
		return fmt.Errorf("set secret: %w", err)
	}
	sealed, keyID, err := s.sealer.Seal([]byte(in.Value))
	if err != nil {
		return fmt.Errorf("seal the secret %q: %w", in.Name, err)
	}
	sec := domain.SealedSecret{Key: in.Name, Ciphertext: sealed, KeyID: keyID, UpdatedAt: s.clock.Now()}
	if err := s.store.SetRepoSecret(ctx, in.Repo, sec, in.By); err != nil {
		return fmt.Errorf("store the secret %q of %s: %w", in.Name, in.Repo.Key(), err)
	}
	return nil
}

// RemoveSecret drops the stored value of the repository's secret in.Name: domain.ErrNotFound when none is stored. No
// version of the spec is saved.
func (s *Service) RemoveSecret(ctx context.Context, in domain.RepoSecretSet) error {
	if err := s.store.DeleteRepoSecret(ctx, in.Repo, in.Name); err != nil {
		return fmt.Errorf("delete the secret %q of %s: %w", in.Name, in.Repo.Key(), err)
	}
	return nil
}

// Merge adds the newest spec of the settings repository to p, the org policy of its task's Box egress proxy, with each
// secrets block that has a value stored set. It also gives the version merged. With no settings repository p is as it
// was and the version is 0.
func (s *Service) Merge(ctx context.Context, p domain.Policy, sr domain.SettingsRepo) (domain.Policy, domain.SettingsVersion, error) {
	if _, ok := sr.Repo(); !ok {
		return p, domain.SettingsVersion{}, nil
	}
	spec, v, err := s.Spec(ctx, sr)
	if err != nil {
		return p, v, err
	}
	stored, err := s.store.RepoSecrets(ctx, sr)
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
// merged policy gives it: the block is in the newest spec, no org rule covers its hosts, and a value is stored. With
// no settings repository there is none.
func (s *Service) Value(ctx context.Context, p domain.Policy, sr domain.SettingsRepo, credential string) (domain.CredentialValue, error) {
	name, ok := domain.RepoSecretOf(credential)
	merged, _, err := s.Merge(ctx, p, sr)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	repo, has := sr.Repo()
	if !ok || !has || !merged.Gives(credential) {
		return domain.CredentialValue{}, fmt.Errorf("credential %q of %s: %w", credential, repo.Key(), domain.ErrNotFound)
	}
	sealed, err := s.store.RepoSecret(ctx, sr, name)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("credential %q: %w", credential, err)
	}
	plain, err := s.sealer.Open(sealed.Ciphertext, sealed.KeyID)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("open the secret %q of %s: %w", name, repo.Key(), err)
	}
	return domain.CredentialValue{Value: string(plain)}, nil
}

// Reads are the repositories the newest spec of the settings repository adds to its tasks' read set.
func (s *Service) Reads(ctx context.Context, sr domain.SettingsRepo) ([]domain.Repo, error) {
	spec, _, err := s.Spec(ctx, sr)
	return spec.Read, err
}

// DiffFrom is the change from version base of the settings repository's spec, empty before the first save, to text.
func (s *Service) DiffFrom(ctx context.Context, sr domain.SettingsRepo, base int, text string) ([]domain.DiffLine, error) {
	before := ""
	if base > 0 {
		versions, err := s.store.RepoSpecVersions(ctx, sr)
		if err != nil {
			return nil, fmt.Errorf("list repo spec versions: %w", err)
		}
		i := slices.IndexFunc(versions, func(v domain.SettingsVersion) bool { return v.N == base })
		if i < 0 {
			repo, _ := sr.Repo()
			return nil, fmt.Errorf("repo spec v%d of %s: %w", base, repo.Key(), domain.ErrNotFound)
		}
		before = versions[i].Text
	}
	return settings.Diff(before, text), nil
}

// History lists every version of the settings repository's spec, newest first, each with its diff against the one before.
func (s *Service) History(ctx context.Context, sr domain.SettingsRepo) ([]domain.SettingsEntry, error) {
	versions, err := s.store.RepoSpecVersions(ctx, sr)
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

// AllowBlocked adds the requests to their repository's spec as one version and settles them in every task on it. A
// request an org rule covers, an ask entry held, or on a forge host is refused: the spec could not widen it.
func (s *Service) AllowBlocked(ctx context.Context, ids []domain.BlockedID, by domain.Person) (domain.RepoSpecAllow, error) {
	rows, scope, sr, err := s.allowable(ctx, ids)
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	cur, err := s.Current(ctx, sr)
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	text := cur.Text
	var hosts []domain.HostPort
	for _, l := range scope.Lines {
		host := domain.HostPort{Host: domain.HostPattern(l.Host), Port: l.Port}
		if text, err = s.parser.AllowHost(text, host, l.Entry); err != nil {
			return domain.RepoSpecAllow{}, fmt.Errorf("allow %s %s in the repo spec: %w", host, l.Entry, err)
		}
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	note := "Allow, This repository on blocked request " + domain.BlockedNote(rows)
	saved, err := s.Save(ctx, domain.RepoSpecSave{Repo: scope.Repo, SettingsSave: domain.SettingsSave{Base: cur.N, Text: text, Note: note, By: by}})
	if err != nil {
		return domain.RepoSpecAllow{}, err
	}
	if _, err := s.store.SettleBlocked(ctx, scope, domain.AllowedRepo, string(by), s.clock.Now()); err != nil {
		return domain.RepoSpecAllow{}, fmt.Errorf("settle blocked requests: %w", err)
	}
	return domain.RepoSpecAllow{Repo: scope.Repo, Hosts: hosts, Version: saved.Version.N}, nil
}

func (s *Service) rowOn(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, domain.Task, error) {
	b, err := s.store.BlockedRequest(ctx, id)
	if err != nil {
		return b, domain.Task{}, fmt.Errorf("blocked request %d: %w", id, err)
	}
	t, err := s.store.Load(ctx, b.Task)
	if err != nil {
		return b, t, fmt.Errorf("task %s: %w", b.Task, err)
	}
	return b, t, nil
}

// OrgRules reads the newest org settings once and returns the name of the rule that covers a host and port, empty when
// none does. A request an org rule covers cannot be allowed for the repository, which AllowBlocked refuses by the same
// answer.
func (s *Service) OrgRules(ctx context.Context) (func(host string, port int) string, error) {
	org, err := s.org.Newest(ctx)
	if err != nil {
		return nil, fmt.Errorf("read org settings: %w", err)
	}
	return orgRuleName(org), nil
}

func orgRuleName(org domain.Settings) func(host string, port int) string {
	return func(host string, port int) string {
		r, _ := org.CoveringRule(host, port)
		return r.Name
	}
}

// allowable is the rows of ids and the scope they settle, all on one repository.
func (s *Service) allowable(ctx context.Context, ids []domain.BlockedID) ([]domain.BlockedRequest, domain.BlockedScope, domain.SettingsRepo, error) {
	org, err := s.org.Newest(ctx)
	if err != nil {
		return nil, domain.BlockedScope{}, domain.SettingsRepo{}, fmt.Errorf("allow for the repository: %w", err)
	}
	covered := orgRuleName(org)
	var rows []domain.BlockedRequest
	var sr domain.SettingsRepo
	var repo domain.Repo
	for _, id := range ids {
		b, t, err := s.rowOn(ctx, id)
		if err != nil {
			return nil, domain.BlockedScope{}, sr, err
		}
		own, has := t.SettingsRepo().Repo()
		if len(rows) == 0 {
			sr, repo = t.SettingsRepo(), own
		}
		if !has || !b.AllowsForRepo() || covered(b.Host, b.Port) != "" || own != repo {
			return nil, domain.BlockedScope{}, sr, fmt.Errorf("blocked request %s for %s: %w", b.Request(), repo.Path, domain.ErrRefused)
		}
		rows = append(rows, b)
	}
	if len(rows) == 0 {
		return nil, domain.BlockedScope{}, sr, fmt.Errorf("allow for the repository: no request: %w", domain.ErrNotFound)
	}
	scope := domain.BlockedScopeOf(rows)
	scope.Repo = repo
	return rows, scope, sr, nil
}
