package docker

import (
	"slices"
	"testing"
)

// A git from conda names its own certificates in its config, which only GIT_SSL_CAINFO beats.
func TestAPartPointsGitAtTheProxysCertificates(t *testing.T) {
	d, err := New(Config{Prefix: "moorft-trust"})
	if err != nil {
		t.Fatal(err)
	}
	if args := d.trustArgs(layout{}, "boxca"); !slices.Contains(args, "GIT_SSL_CAINFO=/ca/bundle.pem") {
		t.Errorf("git is not pointed at the proxy's certificates: %q", args)
	}
}
