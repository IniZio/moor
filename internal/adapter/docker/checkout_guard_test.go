package docker

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// localRepo is a bare repository on this host with one commit of a README, as a file URL.
func localRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	sh(t, "git", "init", "-q", "-b", "main", work)
	writeFile(t, filepath.Join(work, "README.md"), "hello\n")
	sh(t, "git", "-C", work, "add", "README.md")
	sh(t, "git", "-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed", "commit", "-qm", "seed")
	sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(dir, "src", "example-org", "app.git"))
	return "file://" + filepath.Join(dir, "src", "example-org", "app.git")
}

// guardedCheckout runs the checkout script on this host into ws/app, refusing a tree moor did not check out.
func guardedCheckout(t *testing.T, url, ws string) (string, error) {
	t.Helper()
	tmp := t.TempDir()
	script := strings.ReplaceAll(strings.ReplaceAll(checkoutScript, "/tmp/", tmp+"/"), "/workspace", ws)
	cmd := exec.Command("sh", "-c", script, "sh", url, "example.org", "", "", "", "0", "app", "guard")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + tmp, "HTTP_PROXY=", "HTTPS_PROXY=", "NO_PROXY=", "SSL_CERT_FILE="}
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// tree is every path below dir with its content, so a test can tell a tree was left byte for byte.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		out[p] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return lines[len(lines)-1]
}

func TestACheckoutInAHeldBoxRefusesAPersonsOwnCloneAndLeavesIt(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	own := filepath.Join(ws, "app")
	sh(t, "git", "init", "-q", own)
	writeFile(t, filepath.Join(own, "notes.txt"), "mine\n")
	before := tree(t, own)
	out, err := guardedCheckout(t, url, ws)
	want := "/workspace/app in this Box holds a checkout that moor did not make. Move or remove it, or start the task in another Box."
	if err == nil || !strings.Contains(strings.ReplaceAll(out, ws, "/workspace"), want) {
		t.Fatalf("checkout gave %v: %s, want it refused with %q", err, out, want)
	}
	after := tree(t, own)
	if len(after) != len(before) {
		t.Fatalf("the clone holds %d files after the refusal, want the %d it held", len(after), len(before))
	}
	for p, b := range before {
		if after[p] != b {
			t.Errorf("%s changed in the refused checkout", p)
		}
	}
}

func TestACheckoutInAHeldBoxRefusesAFolderOfFilesMoorDidNotPutThere(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	mkdir(t, filepath.Join(ws, "app"))
	writeFile(t, filepath.Join(ws, "app", "draft.txt"), "mine\n")
	out, err := guardedCheckout(t, url, ws)
	want := "/workspace/app in this Box holds files that moor did not check out. Move or remove them, or start the task in another Box."
	if err == nil || !strings.Contains(strings.ReplaceAll(out, ws, "/workspace"), want) {
		t.Fatalf("checkout gave %v: %s, want it refused with %q", err, out, want)
	}
	if b, err := os.ReadFile(filepath.Join(ws, "app", "draft.txt")); err != nil || string(b) != "mine\n" {
		t.Errorf("the person's file is %q, %v after the refusal", b, err)
	}
}

func TestACheckoutInAHeldBoxChecksAFreshFolderOutAndKeepsItsOwnTreeAfter(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	first, err := guardedCheckout(t, url, ws)
	if err != nil || !strings.Contains(first, "main at ") {
		t.Fatalf("a fresh folder gave %v: %s, want it checked out", err, first)
	}
	if b, err := os.ReadFile(filepath.Join(ws, "app", "README.md")); err != nil || string(b) != "hello\n" {
		t.Fatalf("/workspace/app/README.md is %q, %v", b, err)
	}
	writeFile(t, filepath.Join(ws, "app", "work.txt"), "the first task's work\n")
	second, err := guardedCheckout(t, url, ws)
	if err != nil || lastLine(second) != lastLine(first) {
		t.Fatalf("a second checkout gave %v: %q, want what the first checked out, %q", err, second, lastLine(first))
	}
	if _, err := os.Stat(filepath.Join(ws, "app", "work.txt")); err != nil {
		t.Errorf("the kept tree lost the first task's work: %v", err)
	}
}

func TestACheckoutInAHeldBoxStartsAgainAfterOneOfItsOwnWasCutShort(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	mkdir(t, filepath.Join(ws, "app", ".git"))
	writeFile(t, filepath.Join(ws, "app", ".git", "moor-begun"), "")
	if out, err := guardedCheckout(t, url, ws); err != nil || !strings.Contains(out, "main at ") {
		t.Fatalf("a checkout moor began and did not end gave %v: %s, want it checked out afresh", err, out)
	}
}

func TestAGuardedCheckoutAfterAFailedOneTakesTheFilesPlacedBeforeItAsMoors(t *testing.T) {
	t.Parallel()
	url, ws := localRepo(t), t.TempDir()
	script := strings.ReplaceAll(placeScript, "/workspace", ws)
	if out, err := exec.Command("sh", "-c", script, "sh", strings.TrimPrefix(url, "file://"), "", "app", "README.md").CombinedOutput(); err != nil {
		t.Fatalf("place: %v: %s", err, out)
	}
	if out, err := guardedCheckout(t, url, ws); err != nil || !strings.Contains(out, "main at ") {
		t.Fatalf("a checkout after the placement gave %v: %s, want it checked out", err, out)
	}
}
