package yamlfile

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IniZio/moor/internal/domain"
)

// SetSecretState writes state in place of the secret key names, a credential's field from domain.SecretKey, keeping the
// rest of the document as it is. A GitHub App with no webhook_secret gets one.
func SetSecretState(text []byte, key string, state domain.SecretState) ([]byte, error) {
	doc, secrets, err := ParseSettings(text)
	switch {
	case err != nil:
		return nil, err
	case len(secrets) > 0:
		return nil, fmt.Errorf("%w: the document holds a typed secret", ErrInvalid)
	case doc.src == nil:
		return nil, fmt.Errorf("%w: the settings name no secret %s", ErrInvalid, key)
	}
	n := secretNode(doc.src.Content[0], key)
	if n == nil {
		return nil, fmt.Errorf("%w: the settings name no secret %s", ErrInvalid, key)
	}
	n.Value, n.Style, n.Tag, n.LineComment = string(state), 0, "!!str", ""
	return doc.Render()
}

// secretNode is the scalar of the secret key names in the settings mapping root, or nil.
func secretNode(root *yaml.Node, key string) *yaml.Node {
	name, field, _ := strings.Cut(key, "/")
	cred := value(root, "credentials")
	if cred == nil {
		return nil
	}
	if cred = value(cred, name); cred == nil {
		return nil
	}
	if field == domain.FieldValue {
		return value(cred, field)
	}
	app := value(cred, "github_app")
	if app == nil || (field != domain.FieldPrivateKey && field != domain.FieldWebhookSecret) {
		return nil
	}
	if n := value(app, field); n != nil {
		return n
	}
	n := str(string(domain.SecretNotSet))
	app.Content = append(app.Content, str(field), n)
	return n
}
