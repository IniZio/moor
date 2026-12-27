package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestABoxEnvNameTheBoxSetsItselfIsRefusedInAnyCase(t *testing.T) {
	for _, name := range []string{
		"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy",
		"YARN_HTTPS_PROXY", "yarn_https_proxy", "YARN_HTTP_PROXY", "Yarn_Http_Proxy",
	} {
		if _, err := domain.ParseEnvName(name); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("box_env name %q gave %v, want a refusal, as the Box sets it from its proxy", name, err)
		}
	}
	for _, name := range []string{"QUAY_TOKEN", "YARN_CACHE_FOLDER"} {
		if got, err := domain.ParseEnvName(name); err != nil || got != name {
			t.Errorf("box_env name %q gave %q, %v, want it accepted", name, got, err)
		}
	}
}
