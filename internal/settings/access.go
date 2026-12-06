package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// ErrNoApp is a call that needs the GitHub App when the settings hold none with its private key set.
var ErrNoApp = errors.New("the settings hold no GitHub App with its private key set")

// current is the newest version, read as stored.
func (s *Service) current(ctx context.Context) (domain.SettingsVersion, Parsed, error) {
	cur, err := s.newest(ctx)
	if err != nil {
		return cur, Parsed{}, err
	}
	parsed, err := s.parser.Read(cur.Text)
	if err != nil {
		return cur, Parsed{}, fmt.Errorf("read settings v%d: %w", cur.N, err)
	}
	return cur, parsed, nil
}

// Harnesses picks the launcher a new task runs when it names none, from the newest version, and the experiment arm
// that chose it.
func (s *Service) Harnesses(ctx context.Context) (domain.Harnesses, error) {
	_, parsed, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	return parsed.Settings.HarnessFor, nil
}

// Newest is the newest version's settings, which a repository spec adds to.
func (s *Service) Newest(ctx context.Context) (domain.Settings, error) {
	_, parsed, err := s.current(ctx)
	return parsed.Settings, err
}

// HeldOut is the held-out set of the newest version.
func (s *Service) HeldOut(ctx context.Context) (domain.HeldOut, error) {
	_, parsed, err := s.current(ctx)
	return parsed.Settings.HeldOut, err
}

// Policy is what the proxy of kind enforces now for a task that may read reads and whose forge actions grant the
// repositories granted, read from the newest version and the stored secrets. portal is the rule that lets the desk
// reach the portal. Its version moves on with each save and each secret write, so a running proxy drops what it holds.
func (s *Service) Policy(ctx context.Context, kind domain.ProxyKind, portal domain.Rule, reads domain.ReadSet, granted []domain.Repo) (domain.Policy, error) {
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.Policy{}, err
	}
	gen, err := s.store.SecretGeneration(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("secret generation: %w", err)
	}
	return withheld(parsed.Settings, parsed.Settings.PolicyFor(kind, cur.N+gen, portal, reads, stored), granted), nil
}

// withStored is the newest version, read as stored, and the keys of the stored org secrets.
func (s *Service) withStored(ctx context.Context) (domain.SettingsVersion, Parsed, []string, error) {
	cur, parsed, err := s.current(ctx)
	if err != nil {
		return cur, parsed, nil, err
	}
	chips, err := s.store.OrgSecrets(ctx)
	if err != nil {
		return cur, parsed, nil, fmt.Errorf("stored secrets: %w", err)
	}
	stored := make([]string, len(chips))
	for i, c := range chips {
		stored[i] = c.Name
	}
	return cur, parsed, stored, nil
}

// withheld is p, the settings' policy, whose proxy adds each GitHub App credential only on a call to a repository in
// granted, and names it as withheld for lack of a grant on any other. With none granted it adds none at all.
func withheld(set domain.Settings, p domain.Policy, granted []domain.Repo) domain.Policy {
	for name := range p.Set {
		if c, _ := set.Credential(name); c.App != nil {
			p.Ungranted.Credentials = append(p.Ungranted.Credentials, name)
			if len(granted) == 0 {
				delete(p.Set, name)
			}
		}
	}
	slices.Sort(p.Ungranted.Credentials)
	p.Ungranted.Granted = granted
	return p
}

// Value is what the named credential adds for a task that may read reads and whose forge token for a repository asks
// scope of it, only when the newest version gives it to the proxy of kind: its stored value, or for a GitHub App a
// token minted for the task's repository that asks its scope, or for other when other is in reads, a token that asks
// other's scope, or reads it when only the task's repository is granted.
func (s *Service) Value(ctx context.Context, kind domain.ProxyKind, reads domain.ReadSet, scope func(domain.Repo) domain.ForgeScope, name, other string) (domain.CredentialValue, error) {
	repo := reads.Own
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	pol := parsed.Settings.PolicyFor(kind, cur.N, domain.Rule{}, reads, stored)
	c, _ := parsed.Settings.Credential(name)
	if !pol.Gives(name) || ungranted(c, scope, repo, other) {
		return domain.CredentialValue{}, fmt.Errorf("credential %q on the %s proxy: %w", name, kind, domain.ErrNotFound)
	}
	read, ok, err := readOf(pol, c, other)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	if ok {
		return s.mintOn(ctx, c, read, scope(read), stored)
	}
	if c.App == nil {
		v, err := s.open(ctx, domain.SecretKey(name, domain.FieldValue))
		return domain.CredentialValue{Value: string(v)}, err
	}
	return s.mint(ctx, c, repo, scope(repo), stored)
}

// ungranted is true for a GitHub App credential when neither the task's repository nor other has a forge action.
func ungranted(c domain.Credential, scope func(domain.Repo) domain.ForgeScope, repo domain.Repo, other string) bool {
	if c.App == nil || !scope(repo).None() {
		return false
	}
	return other == "" || scope(domain.Repo{Host: repo.Host, Path: domain.RepoPath(other)}).None()
}

// mintOn is a token of c for repo that asks scope, or one that reads repo when scope asks nothing.
func (s *Service) mintOn(ctx context.Context, c domain.Credential, repo domain.Repo, scope domain.ForgeScope, stored []string) (domain.CredentialValue, error) {
	if scope.None() {
		return s.mintRead(ctx, c, repo, stored)
	}
	return s.mint(ctx, c, repo, scope, stored)
}

func (s *Service) mint(ctx context.Context, c domain.Credential, repo domain.Repo, scope domain.ForgeScope, stored []string) (domain.CredentialValue, error) {
	keys, err := s.appKeys(ctx, c, stored)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	v, err := s.minter.Mint(ctx, keys, repo, scope)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("mint a token of %q for %s: %w", c.Name, repo, err)
	}
	return v, nil
}

// BuildPolicy is what the Box egress proxy of a warm build that may read reads enforces now, as
// domain.BuildPolicyFor says.
func (s *Service) BuildPolicy(ctx context.Context, reads domain.ReadSet) (domain.Policy, error) {
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.Policy{}, err
	}
	gen, err := s.store.SecretGeneration(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("secret generation: %w", err)
	}
	return parsed.Settings.BuildPolicyFor(cur.N+gen, reads, stored), nil
}

// BuildValue is a token that only reads the build's repository, or the member other of reads, for a warm build's
// GitHub App rules.
func (s *Service) BuildValue(ctx context.Context, reads domain.ReadSet, name, other string) (domain.CredentialValue, error) {
	repo := reads.Own
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	c, _ := parsed.Settings.Credential(name)
	pol := parsed.Settings.BuildPolicyFor(cur.N, reads, stored)
	if !pol.Gives(name) || c.App == nil {
		return domain.CredentialValue{}, fmt.Errorf("credential %q on a warm build's proxy: %w", name, domain.ErrNotFound)
	}
	read, ok, err := readOf(pol, c, other)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	if !ok {
		read = repo
	}
	return s.mintRead(ctx, c, read, stored)
}

// readOf is the read set member other names when it is not the policy's own, refused when it is off the set.
func readOf(pol domain.Policy, c domain.Credential, other string) (domain.Repo, bool, error) {
	if other == "" || strings.EqualFold(other, string(pol.Repo.Path)) {
		return domain.Repo{}, false, nil
	}
	if c.App == nil || !pol.Reads(c.Name) {
		return domain.Repo{}, false, fmt.Errorf("credential %q for %s: %w", c.Name, other, domain.ErrNotFound)
	}
	r, ok := pol.Lists(other)
	if !ok {
		return domain.Repo{}, false, &domain.RefusedError{Reason: domain.NotReadable(other)}
	}
	return r, true, nil
}

func (s *Service) mintRead(ctx context.Context, c domain.Credential, repo domain.Repo, stored []string) (domain.CredentialValue, error) {
	keys, err := s.appKeys(ctx, c, stored)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	v, err := s.minter.MintRead(ctx, keys, repo)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("mint a read token of %q for %s: %w", c.Name, repo, err)
	}
	return v, nil
}

// GitHubApp is the newest version's GitHub App with its secrets open, for the hook and the answers.
func (s *Service) GitHubApp(ctx context.Context) (domain.AppKeys, error) {
	_, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.AppKeys{}, err
	}
	c, ok := parsed.Settings.GitHubApp()
	if !ok || !parsed.Settings.CredentialSet(c.Name, stored) {
		return domain.AppKeys{}, ErrNoApp
	}
	return s.appKeys(ctx, c, stored)
}

// appKeys opens the App's private key, and its webhook secret when stored lists one.
func (s *Service) appKeys(ctx context.Context, c domain.Credential, stored []string) (domain.AppKeys, error) {
	keys := domain.AppKeys{AppID: c.App.AppID, APIURL: c.App.APIURL}
	var err error
	if keys.PrivateKey, err = s.open(ctx, domain.SecretKey(c.Name, domain.FieldPrivateKey)); err != nil {
		return domain.AppKeys{}, err
	}
	if hook := domain.SecretKey(c.Name, domain.FieldWebhookSecret); slices.Contains(stored, hook) {
		keys.WebhookSecret, err = s.open(ctx, hook)
	}
	return keys, err
}

func (s *Service) open(ctx context.Context, key string) ([]byte, error) {
	sealed, err := s.store.Secret(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("secret %q: %w", key, err)
	}
	plain, err := s.sealer.Open(sealed.Ciphertext, sealed.KeyID)
	if err != nil {
		return nil, fmt.Errorf("open the secret %q: %w", key, err)
	}
	return plain, nil
}

// RecordBlocked stores a request a proxy refused, or a portal tool call moor refused, with the resource it was refused
// and the grant it lacks, counting a repeat on the row it already has.
func (s *Service) RecordBlocked(ctx context.Context, h domain.BlockedHit) error {
	if err := h.Validate(); err != nil {
		return fmt.Errorf("blocked request report: %w", err)
	}
	h = h.Classified()
	h.At = s.clock.Now()
	if err := s.store.RecordBlocked(ctx, h); err != nil {
		return fmt.Errorf("record blocked request: %w", err)
	}
	return nil
}

// BlockedRequests lists the task's blocked requests, oldest first.
func (s *Service) BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error) {
	out, err := s.store.BlockedRequests(ctx, task)
	if err != nil {
		return nil, fmt.Errorf("blocked requests of %s: %w", task, err)
	}
	return out, nil
}

// Allow adds the blocked request's entry to its rule, or a rule for its host, as a new version noting the
// request, and marks it allowed. An entry already there is answered instead of a new one.
func (s *Service) Allow(ctx context.Context, task domain.TaskID, id domain.BlockedID, by domain.Person) (domain.AllowedLine, error) {
	b, err := s.blocked(ctx, task, id)
	if err != nil {
		return domain.AllowedLine{}, err
	}
	if !b.Allowable() {
		return domain.AllowedLine{}, fmt.Errorf("blocked request %s on the %s proxy: %w", b.Request(), b.Proxy, domain.ErrRefused)
	}
	cur, err := s.Current(ctx)
	if err != nil {
		return domain.AllowedLine{}, err
	}
	text, line, err := s.parser.AllowEntry(cur.Text, b.Rule, b.Entry, domain.HostPort{Host: domain.HostPattern(b.Host), Port: b.Port})
	if err != nil {
		return domain.AllowedLine{}, fmt.Errorf("allow %s: %w", b.Request(), err)
	}
	note := fmt.Sprintf("Allow on blocked request %s of task #%s", b.Request(), task)
	saved, err := s.Save(ctx, domain.SettingsSave{Base: cur.N, Text: text, Note: note, By: by})
	if err != nil {
		return domain.AllowedLine{}, err
	}
	if err := s.decide(ctx, id, domain.Allowed, by); err != nil {
		return domain.AllowedLine{}, err
	}
	return domain.AllowedLine{Line: line, Version: saved.Version.N}, nil
}

// AllowForTask allows the blocked request an ask list holds for its task alone, leaving settings as they are. A
// request already allowed in settings stays so.
func (s *Service) AllowForTask(ctx context.Context, task domain.TaskID, id domain.BlockedID, by domain.Person) error {
	b, err := s.blocked(ctx, task, id)
	if err != nil {
		return err
	}
	if !b.AllowsForTask() {
		return fmt.Errorf("blocked request %s on the %s proxy: %w", b.Request(), b.Proxy, domain.ErrRefused)
	}
	if b.Decision == domain.Allowed {
		return nil
	}
	return s.decide(ctx, id, domain.AllowedForTask, by)
}

// Dismiss keeps the blocked request on the task as dismissed.
func (s *Service) Dismiss(ctx context.Context, task domain.TaskID, id domain.BlockedID, by domain.Person) error {
	if _, err := s.blocked(ctx, task, id); err != nil {
		return err
	}
	return s.decide(ctx, id, domain.Dismissed, by)
}

func (s *Service) decide(ctx context.Context, id domain.BlockedID, d domain.Decision, by domain.Person) error {
	if err := s.store.DecideBlocked(ctx, id, d, string(by), s.clock.Now()); err != nil {
		return fmt.Errorf("decide blocked request %d: %w", id, err)
	}
	return nil
}

// blocked is the row of id, when it is on task.
func (s *Service) blocked(ctx context.Context, task domain.TaskID, id domain.BlockedID) (domain.BlockedRequest, error) {
	b, err := s.store.BlockedRequest(ctx, id)
	if err == nil && b.Task != task {
		err = domain.ErrNotFound
	}
	if err != nil {
		return domain.BlockedRequest{}, fmt.Errorf("blocked request %d of task %s: %w", id, task, err)
	}
	return b, nil
}
