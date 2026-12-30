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
// repositories granted, read from the newest version and the stored secrets. own is the person whose own agent keys
// the task uses, empty for one that uses the team's. portal is the rule that lets the desk reach the portal. Its
// version moves on with each save and each secret write, own ones included, so a running proxy drops what it holds.
func (s *Service) Policy(ctx context.Context, kind domain.ProxyKind, own domain.Person, portal domain.Rule, reads domain.ReadSet, granted []domain.Repo) (domain.Policy, error) {
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.Policy{}, err
	}
	gen, err := s.store.SecretGeneration(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("secret generation: %w", err)
	}
	p := ownKeys(parsed.Settings.PolicyFor(kind, cur.N+gen, portal, reads, stored), own)
	return withheld(parsed.Settings, p, granted), nil
}

// ownKeys is p giving each model rule's credential to a task that own started by hand, whether or not the team stored
// a value: the value is own's, and Value refuses with a reason when own has none.
func ownKeys(p domain.Policy, own domain.Person) domain.Policy {
	if own == "" {
		return p
	}
	for _, r := range p.Rules {
		if r.Model() && r.Credential != "" {
			p.Set[r.Credential] = true
		}
	}
	return p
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

// Asker is the task a proxy reads a value for: what its forge token for each repository asks, and the person whose
// own agent keys it uses, empty for one that uses the organisation's.
type Asker struct {
	Scope func(domain.Repo) domain.ForgeScope
	Own   domain.Person
}

// Value is what the named credential adds for a task that may read reads and whose forge token for a repository asks
// scope of it, only when the newest version gives it to the proxy of kind: its stored value, or for a GitHub App a
// token minted for the task's repository that asks its scope, or for other when other is in reads, a token that asks
// other's scope, or reads it when only the task's repository is granted. For a task own started by hand, an agent key
// is own's value alone, never the team's.
func (s *Service) Value(ctx context.Context, kind domain.ProxyKind, reads domain.ReadSet, by Asker, name, other string) (domain.CredentialValue, error) {
	repo, own, scope := reads.Own, by.Own, by.Scope
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	pol := ownKeys(parsed.Settings.PolicyFor(kind, cur.N, domain.Rule{}, reads, stored), own)
	c, _ := parsed.Settings.Credential(name)
	if !pol.Gives(name) || ungranted(c, scope, repo, other) {
		return domain.CredentialValue{}, fmt.Errorf("credential %q on the %s proxy: %w", name, kind, domain.ErrNotFound)
	}
	if _, agent := parsed.Settings.AgentKey(name); agent && own != "" {
		return s.ownValue(ctx, own, name)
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

// ownValue is own's value of the agent key connection, refused with a reason naming the key when own stored none.
func (s *Service) ownValue(ctx context.Context, own domain.Person, connection string) (domain.CredentialValue, error) {
	sealed, err := s.store.PersonSecret(ctx, own, connection)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.CredentialValue{}, &domain.RefusedError{Reason: domain.NoOwnKey(connection)}
	}
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("own key %q: %w", connection, err)
	}
	plain, err := s.sealer.Open(sealed.Ciphertext, sealed.KeyID)
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("open the own key %q: %w", connection, err)
	}
	return domain.CredentialValue{Value: string(plain)}, nil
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

// HeldPolicy is the policy of a held Box's egress proxy, as domain.Settings.HeldPolicyFor decides it.
func (s *Service) HeldPolicy(ctx context.Context) (domain.Policy, error) {
	cur, parsed, stored, err := s.withStored(ctx)
	if err != nil {
		return domain.Policy{}, err
	}
	gen, err := s.store.SecretGeneration(ctx)
	if err != nil {
		return domain.Policy{}, fmt.Errorf("secret generation: %w", err)
	}
	return parsed.Settings.HeldPolicyFor(cur.N+gen, stored), nil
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
		return nil, fmt.Errorf("open the secret %q: %w: %w", key, domain.ErrUnreadableSecret, err)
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

// AllowForTask allows requests an ask list holds for their task alone; one already allowed in settings stays so.
func (s *Service) AllowForTask(ctx context.Context, ids []domain.BlockedID, by domain.Person) error {
	var open []domain.BlockedID
	for _, id := range ids {
		b, err := s.store.BlockedRequest(ctx, id)
		if err != nil {
			return fmt.Errorf("blocked request %d: %w", id, err)
		}
		if !b.AllowsForTask() {
			return fmt.Errorf("blocked request %s on the %s proxy: %w", b.Request(), b.Proxy, domain.ErrRefused)
		}
		if b.Decision != domain.Allowed {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return nil
	}
	return s.decide(ctx, open, domain.AllowedForTask, by)
}

// Dismiss keeps the blocked requests on their tasks as dismissed.
func (s *Service) Dismiss(ctx context.Context, ids []domain.BlockedID, by domain.Person) error {
	return s.decide(ctx, ids, domain.Dismissed, by)
}

// DismissForRepo keeps the blocked requests refused and out of the Inbox for every task on their repositories.
func (s *Service) DismissForRepo(ctx context.Context, ids []domain.BlockedID, by domain.Person) error {
	if err := s.store.DismissForRepo(ctx, ids, string(by), s.clock.Now()); err != nil {
		return fmt.Errorf("dismiss blocked requests %v for their repositories: %w", ids, err)
	}
	return nil
}

// NotifyAgain undoes a dismissal: the next refusal of the request goes to the Inbox again.
func (s *Service) NotifyAgain(ctx context.Context, ids []domain.BlockedID, _ domain.Person) error {
	if err := s.store.NotifyAgain(ctx, ids); err != nil {
		return fmt.Errorf("notify again of blocked requests %v: %w", ids, err)
	}
	return nil
}

func (s *Service) decide(ctx context.Context, ids []domain.BlockedID, d domain.Decision, by domain.Person) error {
	if err := s.store.DecideBlocked(ctx, ids, d, string(by), s.clock.Now()); err != nil {
		return fmt.Errorf("decide blocked requests %v: %w", ids, err)
	}
	return nil
}
