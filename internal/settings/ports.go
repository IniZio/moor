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
	// RecordBlocked adds a row for a new proxy, host, port and method of the task, or counts one more on it.
	RecordBlocked(ctx context.Context, h domain.BlockedHit) error
	BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error)
	BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error)
	DecideBlocked(ctx context.Context, id domain.BlockedID, d domain.Decision, by string, at time.Time) error
}

// Parsed is a document that passed the parser. Text is the document with every secret replaced by its state,
// Settings is the whole document as typed settings. Dropped says a key the text held is no longer used, or is empty.
type Parsed struct {
	Text     string
	Secrets  []domain.NewSecret
	Settings domain.Settings
	Dropped  string
}

// Parser checks a document as typed. It returns an *domain.InvalidSettingsError for a document with problems.
// AllowEntry adds a blocked request's entry to a stored document, under its rule or in a new rule for host, and
// says which line holds it.
type Parser interface {
	Parse(text string) (Parsed, error)
	AllowEntry(text, rule, entry string, host domain.HostPort) (string, int, error)
	// SetSecretState writes state in place of the secret key names in a stored document.
	SetSecretState(text, key string, state domain.SecretState) (string, error)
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
