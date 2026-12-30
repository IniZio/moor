package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

const fullHost = `{"docker":"","kvm":true,"tun":true,"swap_free":8589934592,"swap_floor":6442450944,"processors":4,"cpu_floor":2,"user_manager":true,"linger":true}`

// hostRig is a laptop and a host: a fake ssh first on PATH that runs the remote command with sh in the host's HOME, a
// portal that hands out a join token and names a signed runner release, and the release's tarball.
type hostRig struct {
	srv   *httptest.Server
	home  string
	sshed string
	seen  []string
	// linkedOn is the look at GET /api/hosts that first says the machine is linked, 0 for never.
	linkedOn int
	looks    int
	waits    int
}

func newHostRig(t *testing.T, check string, published bool) *hostRig {
	t.Helper()
	g := &hostRig{home: t.TempDir(), linkedOn: 1}
	oldSleep := linkSleep
	linkSleep = func(context.Context, time.Duration) error { g.waits++; return nil }
	t.Cleanup(func() { linkSleep = oldSleep })
	bin := t.TempDir()
	g.sshed = filepath.Join(bin, "ssh.log")
	put := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put("ssh", `printf '%s\n' "$*" >> "$SSH_LOG"
for last; do :; done
cd "$HOST_HOME" && HOME="$HOST_HOME" exec sh -c "$last"`)
	put("uname", "echo Linux devbox x86_64")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SSH_LOG", g.sshed)
	t.Setenv("HOST_HOME", g.home)

	runner := "#!/bin/sh\ncase \"$1\" in\ncheck) echo '" + check + "';;\njoin) echo \"$*\" > \"$HOME/joined\"; echo Started the runner as a systemd user service.; echo Logs: journalctl --user -u moor-runner-m-abc.service;;\nesac\n"
	tgz := tarball(t, runner)
	sum := sha256.Sum256(tgz)
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := releaseKey
	releaseKey = func() (ed25519.PublicKey, error) { return pub, nil }
	t.Cleanup(func() { releaseKey = old })

	const name = "moor-runner-1.0.0-linux-amd64.tar.gz"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/runner/release", func(w http.ResponseWriter, r *http.Request) {
		g.seen = append(g.seen, "GET "+r.URL.RequestURI())
		if !published {
			http.Error(w, "This moor publishes no runner release.", http.StatusNotFound)
			return
		}
		u := wire.Update{Build: "1.0.0", URL: g.srv.URL + "/download/v1.0.0/" + name, SHA256: hex.EncodeToString(sum[:])}
		u.Signature = ed25519.Sign(priv, wire.SumLine(u.SHA256, name))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(u)
	})
	mux.HandleFunc("GET /download/v1.0.0/"+name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tgz) })
	mux.HandleFunc("GET /api/hosts", func(w http.ResponseWriter, _ *http.Request) {
		g.looks++
		state := "joining"
		if g.linkedOn > 0 && g.looks >= g.linkedOn {
			state = "linked"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"hosts":[{"id":"m-other","state":"linked"},{"id":"m-abc","state":"`+state+`"}]}`)
	})
	mux.HandleFunc("POST /api/hosts", func(w http.ResponseWriter, r *http.Request) {
		g.seen = append(g.seen, "POST /api/hosts")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"host":{"id":"m-abc"},"join_command":"moor-runner join -portal `+g.srv.URL+` -id m-abc -token TOK -key runner.key"}`)
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func tarball(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	if err := tw.WriteHeader(&tar.Header{Name: "moor-runner", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = z.Close()
	return buf.Bytes()
}

func (g *hostRig) add(t *testing.T, terminal bool, answer string, args ...string) (string, string, int) {
	t.Helper()
	old := isTerminal
	isTerminal = func(io.Reader) bool { return terminal }
	t.Cleanup(func() { isTerminal = old })
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "moor"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "moor", "session.json"), []byte(`{"portal":"`+g.srv.URL+`","token":"tok"}`), 0o600)
	var out, errb bytes.Buffer
	code := Run(context.Background(), append([]string{"host", "add"}, args...), Env{ConfigDir: dir, In: strings.NewReader(answer), Out: &out, Err: &errb, Getenv: func(string) string { return "" }})
	return out.String(), errb.String(), code
}

func (g *hostRig) changed() bool {
	entries, _ := os.ReadDir(g.home)
	return len(entries) > 0
}

func (g *hostRig) joined(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(g.home, "joined"))
	return string(b)
}

func TestHostAddPrintsEachCommandBeforeItRunsAsksOnceAndJoins(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	out, errText, code := g.add(t, true, "y\n", "me@devbox", "--slots", "2")
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, errText, out)
	}
	if n := strings.Count(out, "Go ahead? [y/N]"); n != 1 {
		t.Errorf("%d questions, want one:\n%s", n, out)
	}
	printedBefore(t, out, [][2]string{
		{"me@devbox$ uname -snm", "Changes on me@devbox"},
		{"me@devbox$ ~/.local/bin/moor-runner check -json", "yes  Docker answers"},
		{"me@devbox$ ~/.local/bin/moor-runner join", "Started the runner"},
	})
	if info, err := os.Stat(filepath.Join(g.home, ".local", "bin", "moor-runner")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("moor-runner in ~/.local/bin: %v %v", info, err)
	}
	if j := g.joined(t); !strings.Contains(j, "-id m-abc -token TOK") || !strings.Contains(j, "-name devbox") || !strings.Contains(j, "-slots 2") {
		t.Errorf("join ran with %q", j)
	}
	if last := strings.TrimSpace(out[strings.LastIndex(strings.TrimSpace(out), "\n")+1:]); last != "devbox is linked. It can run tasks and lacks nothing the check reads." {
		t.Errorf("last line %q", last)
	}
	sshed, _ := os.ReadFile(g.sshed)
	if !strings.Contains(string(sshed), "-o BatchMode=yes me@devbox") {
		t.Errorf("ssh ran with %q", sshed)
	}
	t.Logf("moor host add:\n%s", out)
}

func TestHostAddCallsTheHostsAddressAndTheOldOneIsNeverAsked(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, errText, out)
	}
	if got := strings.Join(g.seen, " "); !strings.Contains(got, "POST /api/hosts") || strings.Contains(got, "machines") {
		t.Errorf("the portal was asked %q, want POST /api/hosts and nothing at /api/hosts", got)
	}
}

func TestHostAddSaysLinkedOnlyOnceThePortalSaysSo(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	g.linkedOn = 3
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 0 || g.looks != 3 || g.waits != 2 {
		t.Fatalf("exit %d err %q after %d looks and %d waits, want 3 looks and 2 waits:\n%s", code, errText, g.looks, g.waits, out)
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "devbox is linked. It can run tasks and lacks nothing the check reads.") {
		t.Errorf("output ends %q", out)
	}
	t.Logf("moor host add, linked on the third look:\n%s", out)
}

func TestHostAddFailsNamingTheHostAndItsLogWhenThePortalNeverHearsFromTheRunner(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	g.linkedOn = 0
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 1 || g.looks != 31 || g.waits != 30 {
		t.Fatalf("exit %d err %q after %d looks and %d waits, want 31 looks and 30 waits", code, errText, g.looks, g.waits)
	}
	for _, want := range []string{"me@devbox", "the runner started but the portal has not heard from it for 30 s", "journalctl --user -u moor-runner-m-abc.service"} {
		if !strings.Contains(errText, want) {
			t.Errorf("error %q lacks %q", errText, want)
		}
	}
	if strings.Contains(out, "is linked") {
		t.Errorf("output says linked though the portal never did:\n%s", out)
	}
	t.Logf("moor host add, never linked:\n%s\n%s", out, errText)
}

func printedBefore(t *testing.T, out string, pairs [][2]string) {
	t.Helper()
	for _, pair := range pairs {
		if i, j := strings.Index(out, pair[0]), strings.Index(out, pair[1]); i < 0 || j < 0 || i > j {
			t.Errorf("%q is not printed before %q:\n%s", pair[0], pair[1], out)
		}
	}
}

func TestHostAddWithoutATerminalNeedsYes(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	_, errText, code := g.add(t, false, "", "me@devbox")
	if code != 1 || !strings.Contains(errText, "--yes") || g.changed() || strings.Contains(strings.Join(g.seen, " "), "POST") {
		t.Fatalf("exit %d err %q changed %v seen %q, want a refusal naming --yes and nothing changed", code, errText, g.changed(), g.seen)
	}
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes", "--name", "box-a")
	if code != 0 || strings.Contains(out, "Go ahead?") || !strings.Contains(g.joined(t), "-name box-a") {
		t.Fatalf("exit %d err %q out %q, want a join with no question", code, errText, out)
	}
}

func TestHostAddRefusedAtTheQuestionChangesNothing(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	out, errText, code := g.add(t, true, "n\n", "me@devbox")
	if code != 1 || !strings.Contains(errText, "nothing changed") || g.changed() || strings.Contains(strings.Join(g.seen, " "), "POST") {
		t.Fatalf("exit %d err %q out %q changed %v seen %q", code, errText, out, g.changed(), g.seen)
	}
}

func TestHostAddShowsSshsOwnErrorAndWhatToDo(t *testing.T) {
	g := newHostRig(t, fullHost, true)
	bin := filepath.Dir(g.sshed)
	_ = os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho 'ssh: connect to host devbox port 22: Connection refused' >&2\nexit 255\n"), 0o755)
	_, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 1 || !strings.Contains(errText, "Connection refused") || !strings.Contains(errText, "run `ssh me@devbox` once in your terminal, then try again") {
		t.Fatalf("exit %d err %q", code, errText)
	}
}

func TestHostAddStopsOnAHostWithNoUserServiceManager(t *testing.T) {
	g := newHostRig(t, strings.Replace(fullHost, `"user_manager":true`, `"user_manager":false`, 1), true)
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 1 || !strings.Contains(errText, "systemd user manager") || g.joined(t) != "" || strings.Contains(strings.Join(g.seen, " "), "POST") {
		t.Fatalf("exit %d err %q out %q joined %q", code, errText, out, g.joined(t))
	}
}

func TestHostAddStopsOnAHostThatCannotRunATask(t *testing.T) {
	g := newHostRig(t, strings.Replace(fullHost, `"kvm":true`, `"kvm":false`, 1), true)
	out, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 1 || !strings.Contains(out, "no   /dev/kvm") || !strings.Contains(errText, "/dev/kvm") || g.joined(t) != "" {
		t.Fatalf("exit %d err %q out %q", code, errText, out)
	}
}

func TestHostAddOnAMoorThatPublishesNoRunnerNamesTheOtherPath(t *testing.T) {
	g := newHostRig(t, fullHost, false)
	_, errText, code := g.add(t, false, "", "me@devbox", "--yes")
	if code != 1 || !strings.Contains(errText, "publishes no runner") || !strings.Contains(errText, "Add a host") || g.changed() {
		t.Fatalf("exit %d err %q", code, errText)
	}
}
