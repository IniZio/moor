package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// identityCheckout runs the checkout script on this host into ws/app, with the identity the start carries.
func identityCheckout(t *testing.T, url, ws, name, email string) {
	t.Helper()
	tmp := t.TempDir()
	script := strings.ReplaceAll(strings.ReplaceAll(checkoutScript, "/tmp/", tmp+"/"), "/workspace", ws)
	cmd := exec.Command("sh", "-c", script, "sh", url, "example.org", "", "", "", "0", "app", "", name, email)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + tmp, "HTTP_PROXY=", "HTTPS_PROXY=", "NO_PROXY=", "SSL_CERT_FILE="}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("checkout: %v: %s", err, out)
	}
}

// treeConfig reads a setting of the tree's own git config, empty when it holds none.
func treeConfig(t *testing.T, tree, key string) string {
	t.Helper()
	out, _ := exec.Command("git", "-C", tree, "config", "--local", "--get", key).Output()
	return strings.TrimSpace(string(out))
}

func TestACheckoutWritesTheStartersIdentityToTheTreesOwnConfigFreshAndKept(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	tree := filepath.Join(ws, "app")
	identityCheckout(t, url, ws, "kai-w", "1234567+kai-w@users.noreply.github.com")
	if n, e := treeConfig(t, tree, "user.name"), treeConfig(t, tree, "user.email"); n != "kai-w" || e != "1234567+kai-w@users.noreply.github.com" {
		t.Fatalf("a fresh tree holds %q and %q", n, e)
	}
	identityCheckout(t, url, ws, "moor-app[bot]", "moor-app[bot]@users.noreply.github.com")
	if n, e := treeConfig(t, tree, "user.name"), treeConfig(t, tree, "user.email"); n != "moor-app[bot]" || e != "moor-app[bot]@users.noreply.github.com" {
		t.Fatalf("a kept tree holds %q and %q, want the new starter's", n, e)
	}
}

func TestACheckoutWithNoIdentityWritesNoneToTheTree(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	identityCheckout(t, url, ws, "", "")
	identityCheckout(t, url, ws, "", "")
	tree := filepath.Join(ws, "app")
	if n, e := treeConfig(t, tree, "user.name"), treeConfig(t, tree, "user.email"); n != "" || e != "" {
		t.Fatalf("the tree holds %q and %q, want none", n, e)
	}
}
