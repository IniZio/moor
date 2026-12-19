package settings

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Store is the calls the service makes on the stored versions, secrets and blocked requests.
type Store interface {
	LatestSettings(ctx context.Context) (domain.SettingsVersion, error)
	SettingsVersions(ctx context.Context) ([]domain.SettingsVersion, error)
	SaveSettings(ctx context.Context, w domain.SettingsWrite) (domain.SettingsVersion, error)
	Secret(ctx context.Context, key string) (domain.SealedSecret, error)
	// OrgSecrets lists the org secrets that have a stored value, with who stored each and when.
	OrgSecrets(ctx context.Context) ([]domain.SecretChip, error)
	// SetOrgSecret stores the value of the org secret sec.Key as by's, and DeleteOrgSecret drops it, domain.ErrNotFound
	// when none is stored. Each moves SecretGeneration on.
	SetOrgSecret(ctx context.Context, sec domain.SealedSecret, by domain.Person) error
	DeleteOrgSecret(ctx context.Context, key string) error
	// SecretGeneration counts the writes of every secret, org or repository, so a policy read after one is newer.
	SecretGeneration(ctx context.Context) (int, error)
	// RecordBlocked adds a row for a new proxy, host, port and method of the task, or counts one more on it.
	RecordBlocked(ctx context.Context, h domain.BlockedHit) error
	BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error)
	BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error)
	DecideBlocked(ctx context.Context, ids []domain.BlockedID, d domain.Decision, by string, at time.Time) error
	// DismissForRepo dismisses the rows for their repositories, and every undecided row there for the same request.
	DismissForRepo(ctx context.Context, ids []domain.BlockedID, by string, at time.Time) error
	// NotifyAgain undoes a dismissal, for its whole repository when it was for the repository.
	NotifyAgain(ctx context.Context, ids []domain.BlockedID) error
	// SetPersonSecret stores a person's own sealed value of the connection sec.Key, PersonSecret reads it,
	// domain.ErrNotFound when none is stored, PersonSecrets lists when each of theirs was stored, and
	// DeletePersonSecret drops one, domain.ErrNotFound when none is stored. A set and a delete move SecretGeneration on.
	SetPersonSecret(ctx context.Context, person domain.Person, sec domain.SealedSecret) error
	PersonSecret(ctx context.Context, person domain.Person, connection string) (domain.SealedSecret, error)
	PersonSecrets(ctx context.Context, person domain.Person) (map[string]time.Time, error)
	DeletePersonSecret(ctx context.Context, person domain.Person, connection string) error
}

// Parsed is a document that passed the parser. Text is the document as it is stored, with no secret field, Settings
// is the whole document as typed settings. Dropped says a key the text held is no longer used, or is empty. Secrets are
// the secret values a seed document held, lifted out of Text.
type Parsed struct {
	Text     string
	Settings domain.Settings
	Dropped  string
	Secrets  []domain.NewSecret
}

// Parser checks a document as typed. It returns an *domain.InvalidSettingsError for a document with problems.
// Parse checks one being saved, which may hold no secret field. Read reads a stored or seed one, which may.
type Parser interface {
	Parse(text string) (Parsed, error)
	Read(text string) (Parsed, error)
}

// Minter mints the token a GitHub App credential adds for a task: an installation token limited to repo, asking the
// areas of the task's scope.
type Minter interface {
	Mint(ctx context.Context, app domain.AppKeys, repo domain.Repo, scope domain.ForgeScope) (domain.CredentialValue, error)
	// MintRead mints one that can only read repo, for a warm build.
	MintRead(ctx context.Context, app domain.AppKeys, repo domain.Repo) (domain.CredentialValue, error)
}

// Sealer encrypts a secret value for storage and opens it again for the proxy that adds it.
type Sealer interface {
	Seal(plain []byte) (ciphertext []byte, keyID string, err error)
	Open(sealed []byte, keyID string) ([]byte, error)
}

type Clock interface {
	Now() time.Time
}
