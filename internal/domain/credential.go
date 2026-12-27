package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Credential is a GitHub App the product acts as, the one credential the settings hold fields of. A rule's credential
// that names none is a secret stored under its name's value key. The settings never hold a secret.
type Credential struct {
	Name string
	App  *GitHubApp
}

// GitHubApp is a GitHub App credential. The product mints a token from its private key per task, limited to the task's
// repository. APIURL is GitHub's API address, https://api.github.com/ when empty.
type GitHubApp struct {
	AppID  int64
	APIURL string
}

// The fields of a credential that hold a secret.
const (
	FieldValue         = "value"
	FieldPrivateKey    = "private_key"
	FieldWebhookSecret = "webhook_secret"
)

// SecretKey is the key a secret is stored under: the credential's name and the field.
func SecretKey(credential, field string) string { return credential + "/" + field }

// ParseSecretKey checks a secret's key: a credential's name and one of its secret fields.
func ParseSecretKey(key string) (string, error) {
	name, field, _ := strings.Cut(key, "/")
	if _, err := ParseName(name); err != nil {
		return "", err
	}
	if field != FieldValue && field != FieldPrivateKey && field != FieldWebhookSecret {
		return "", fmt.Errorf("%w: a key is name/%s, name/%s or name/%s", ErrBadSettings, FieldValue, FieldPrivateKey, FieldWebhookSecret)
	}
	return key, nil
}

func (c Credential) validate() error {
	if _, err := ParseName(c.Name); err != nil {
		return err
	}
	if c.App == nil || c.App.AppID <= 0 {
		return errors.New("a credential is a github_app with a positive app_id")
	}
	return nil
}

// CredentialValue is what the proxy adds for a credential: a stored value, or a token minted for the task,
// which expires.
type CredentialValue struct {
	Value   string
	Expires time.Time
	// Lack is what a GitHub token went without, which the portal tells the task once. The proxy is never sent it.
	Lack Lack
}

// AppKeys is a GitHub App credential with its secrets open, for the code that acts as the App.
type AppKeys struct {
	AppID         int64
	PrivateKey    []byte
	WebhookSecret []byte
	APIURL        string
}

// GitHubAPI is GitHub's API address when the credential names none.
const GitHubAPI = "https://api.github.com/"

// API is the App's API address.
func (k AppKeys) API() string {
	if k.APIURL == "" {
		return GitHubAPI
	}
	return k.APIURL
}
