package web

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

const (
	installBuild   = "1.0.0-nightly.42"
	installRelease = "https://releases.example/download"
	installPortal  = "https://moor.example.com"
	fakeMoor       = "#!/bin/sh\necho moor from the tarball\n"
)

func installScriptOf(t *testing.T, cfg Config) *httpResult {
	t.Helper()
	cfg.UserHeader = "X-User"
	h, err := New(cfg, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	w := get(h, "/install.sh", "", "")
	return &httpResult{code: w.Code, body: w.Body.String(), contentType: w.Header().Get("Content-Type")}
}

type httpResult struct {
	code        int
	body        string
	contentType string
}

func releasedConfig() Config {
	return Config{PublicURL: installPortal + "/", Build: installBuild, ReleaseURL: installRelease}
}

func TestInstallScriptAnswersWithoutSignInAndNamesThisBuildsAssets(t *testing.T) {
	t.Parallel()
	got := installScriptOf(t, releasedConfig())
	if got.code != http.StatusOK || !strings.HasPrefix(got.contentType, "text/plain") {
		t.Fatalf("status %d, content type %q", got.code, got.contentType)
	}
	wantIn(t, "install.sh", got.body,
		"#!/bin/sh",
		installRelease+"/v"+installBuild,
		wire.CLIAsset(installBuild, "${os}", "${arch}"),
		"moor login -portal "+installPortal)
}

func TestInstallScriptOfAPortalWithNoReleaseForItsBuildSaysItPublishesNoCommandAndFails(t *testing.T) {
	t.Parallel()
	for name, cfg := range map[string]Config{
		"no release address": {PublicURL: installPortal, Build: installBuild},
		"a dev build":        {PublicURL: installPortal, ReleaseURL: installRelease},
		"no public address":  {Build: installBuild, ReleaseURL: installRelease},
	} {
		got := installScriptOf(t, cfg)
		if got.code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200 so that curl piped to sh runs the script and prints its sentence", name, got.code)
		}
		res := runInstall(t, got.body, installRun{os: "Linux", arch: "x86_64"})
		if res.exit != 1 || !strings.Contains(res.stderr, "publishes no command yet") || strings.Count(res.stderr, "\n") != 1 || res.stdout != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, res.exit, res.stdout, res.stderr)
		}
		res.wantNothingInstalled(t, name)
	}
}

// installRun is one run of the served script in a home folder of its own, with no network and only the tools it names.
type installRun struct {
	os, arch  string
	onPath    bool   // ~/.local/bin is on PATH
	shasum    bool   // only shasum is there, not sha256sum
	noSum     bool   // neither is
	sumOf     string // the sum file's hash; empty is the tarball's own
	downloads bool   // curl fails
}

type installResult struct {
	exit           int
	stdout, stderr string
	home, curlLog  string
}

func (r installResult) wantNothingInstalled(t *testing.T, what string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(r.home, ".local")); err == nil {
		t.Errorf("%s: it left a .local folder in the home", what)
	}
}

func writeFile(t *testing.T, name string, mode os.FileMode, body []byte) {
	t.Helper()
	if err := os.WriteFile(name, body, mode); err != nil {
		t.Fatal(err)
	}
}

// stageRelease puts the tarball the run's system asks for, and its sum file, in rel.
func stageRelease(t *testing.T, rel string, o installRun) {
	t.Helper()
	goos, goarch := map[string]string{"Linux": "linux", "Darwin": "darwin"}[o.os], map[string]string{"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[o.arch]
	asset := wire.CLIAsset(installBuild, goos, goarch)
	tarball := tarOf(t, "moor", fakeMoor)
	sum := o.sumOf
	if sum == "" {
		h := sha256.Sum256(tarball)
		sum = hex.EncodeToString(h[:])
	}
	writeFile(t, filepath.Join(rel, asset), 0o644, tarball)
	writeFile(t, filepath.Join(rel, asset+".sha256"), 0o644, wire.SumLine(sum, asset))
}

// stageTools makes bin the only folder on PATH: the fake curl and uname, and links to the real tools the script uses.
func stageTools(t *testing.T, bin string, o installRun) {
	t.Helper()
	writeFile(t, filepath.Join(bin, "curl"), 0o755, []byte(fakeCurl))
	writeFile(t, filepath.Join(bin, "uname"), 0o755, []byte("#!/bin/sh\ncase \"$1\" in -s) echo \"$FAKE_OS\" ;; -m) echo \"$FAKE_ARCH\" ;; esac\n"))
	tools := []string{"mktemp", "tar", "gzip", "mkdir", "mv", "chmod", "rm", "cut", "cat"}
	sumTool, err := exec.LookPath("sha256sum")
	switch {
	case err != nil:
		t.Skip("no sha256sum on this host")
	case o.shasum:
		writeFile(t, filepath.Join(bin, "shasum"), 0o755, []byte("#!/bin/sh\n[ \"$1 $2\" = \"-a 256\" ] || exit 2\nshift 2\nexec "+sumTool+" \"$@\"\n"))
	case !o.noSum:
		tools = append(tools, "sha256sum")
	}
	for _, tool := range tools {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("this host has no %s", tool)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
}

func runInstall(t *testing.T, script string, o installRun) installResult {
	t.Helper()
	dir := t.TempDir()
	home, bin, rel := filepath.Join(dir, "home"), filepath.Join(dir, "bin"), filepath.Join(dir, "rel")
	for _, d := range []string{home, bin, rel} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stageRelease(t, rel, o)
	stageTools(t, bin, o)
	scriptFile := filepath.Join(dir, "install.sh")
	writeFile(t, scriptFile, 0o644, []byte(script))
	path := bin
	if o.onPath {
		path += ":" + filepath.Join(home, ".local", "bin")
	}
	curlLog := filepath.Join(dir, "curl.log")
	cmd := exec.Command("/bin/sh", scriptFile)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + path, "FAKE_OS=" + o.os, "FAKE_ARCH=" + o.arch, "REL=" + rel, "CURL_LOG=" + curlLog, "CURL_FAILS=" + map[bool]string{true: "1"}[o.downloads]}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	res := installResult{home: home, curlLog: curlLog}
	var ee *exec.ExitError
	if err := cmd.Run(); errors.As(err, &ee) {
		res.exit = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	res.stdout, res.stderr = out.String(), errb.String()
	return res
}

const fakeCurl = `#!/bin/sh
out=; url=
while [ $# -gt 0 ]; do
	case "$1" in -o) out=$2; shift ;; -*) ;; *) url=$1 ;; esac
	shift
done
echo "$url" >> "$CURL_LOG"
[ -z "$CURL_FAILS" ] || exit 22
[ -f "$REL/${url##*/}" ] || exit 22
cat "$REL/${url##*/}" > "$out"
`

func tarOf(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallScriptPutsMoorInTheHomeAndNamesTheLoginToTypeNext(t *testing.T) {
	t.Parallel()
	script := installScriptOf(t, releasedConfig()).body
	for _, c := range []struct {
		name, os, arch, asset string
		onPath, shasum        bool
	}{
		{"linux x86_64", "Linux", "x86_64", wire.CLIAsset(installBuild, "linux", "amd64"), false, false},
		{"darwin arm64 with ~/.local/bin on PATH", "Darwin", "arm64", wire.CLIAsset(installBuild, "darwin", "arm64"), true, false},
		{"linux aarch64 with only shasum", "Linux", "aarch64", wire.CLIAsset(installBuild, "linux", "arm64"), false, true},
	} {
		res := runInstall(t, script, installRun{os: c.os, arch: c.arch, onPath: c.onPath, shasum: c.shasum})
		if res.exit != 0 || res.stderr != "" {
			t.Errorf("%s: exit %d, stderr %q", c.name, res.exit, res.stderr)
			continue
		}
		wantInstalled(t, c.name, res)
		base := installRelease + "/v" + installBuild + "/" + c.asset
		if log, _ := os.ReadFile(res.curlLog); string(log) != base+"\n"+base+".sha256\n" {
			t.Errorf("%s: downloads were %q", c.name, log)
		}
		lines := strings.Split(strings.TrimRight(res.stdout, "\n"), "\n")
		if last := lines[len(lines)-1]; last != "Next: moor login -portal "+installPortal {
			t.Errorf("%s: last line is %q", c.name, last)
		}
		if shown := strings.Contains(res.stdout, `export PATH="$HOME/.local/bin:$PATH"`); shown == c.onPath {
			t.Errorf("%s: PATH line shown = %v with ~/.local/bin on PATH = %v:\n%s", c.name, shown, c.onPath, res.stdout)
		}
	}
}

func wantInstalled(t *testing.T, name string, res installResult) {
	t.Helper()
	moor := filepath.Join(res.home, ".local", "bin", "moor")
	got, err := os.ReadFile(moor)
	if err != nil || string(got) != fakeMoor {
		t.Errorf("%s: installed moor is %q, %v", name, got, err)
	}
	if st, err := os.Stat(moor); err != nil || st.Mode()&0o111 == 0 {
		t.Errorf("%s: moor is not executable: %v", name, err)
	}
}

func TestInstallScriptInstallsNothingAndSaysWhyInOneSentence(t *testing.T) {
	t.Parallel()
	script := installScriptOf(t, releasedConfig()).body
	for _, c := range []struct {
		name string
		run  installRun
		want string
	}{
		{"a wrong sum", installRun{os: "Linux", arch: "x86_64", sumOf: strings.Repeat("0", 64)}, "checksum"},
		{"an unknown processor", installRun{os: "Linux", arch: "riscv64"}, "riscv64"},
		{"an unknown system", installRun{os: "FreeBSD", arch: "x86_64"}, "FreeBSD"},
		{"a failed download", installRun{os: "Linux", arch: "x86_64", downloads: true}, "download"},
		{"no sum tool", installRun{os: "Linux", arch: "x86_64", noSum: true}, "sha256sum"},
	} {
		res := runInstall(t, script, c.run)
		if res.exit != 1 || res.stdout != "" || strings.Count(res.stderr, "\n") != 1 || !strings.Contains(res.stderr, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want one line naming %q", c.name, res.exit, res.stdout, res.stderr, c.want)
		}
		res.wantNothingInstalled(t, c.name)
	}
}
