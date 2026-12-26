package signin

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// sealCookie is v sealed for a cookie: the key id, a dot, and the sealed JSON.
func sealCookie(box Sealer, v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("seal a sign-in cookie: %w", err)
	}
	sealed, keyID, err := box.Seal(plain)
	if err != nil {
		return "", fmt.Errorf("seal a sign-in cookie: %w", err)
	}
	return keyID + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// openCookie reads into v a cookie seal made for kind.
func openCookie(box Sealer, cookie, kind string, v any) error {
	keyID, enc, ok := strings.Cut(cookie, ".")
	if !ok {
		return errors.New("not a sealed cookie")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return fmt.Errorf("decode the cookie: %w", err)
	}
	plain, err := box.Open(sealed, keyID)
	if err != nil {
		return fmt.Errorf("open the cookie: %w", err)
	}
	var k struct {
		Kind string `json:"k"`
	}
	if err := json.Unmarshal(plain, &k); err != nil || k.Kind != kind {
		return errors.New("a cookie of another kind")
	}
	return json.Unmarshal(plain, v) //nolint:wrapcheck // the caller refuses any error alike
}
