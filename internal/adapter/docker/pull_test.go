package docker

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// fakeDocker puts a docker on the PATH that has every image but the ones whose name holds "absent", and pulls any.
func fakeDocker(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"image inspect\") case \"$5\" in *absent*) exit 1;; esac;;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestOnlyAnImageThatWasPulledIsToldAndWithHowLongItTook(t *testing.T) {
	fakeDocker(t)
	d, err := New(Config{Prefix: "moorft-pull"})
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	l := layout{inner: netip.MustParsePrefix("10.9.0.0/24"), spec: Spec{
		Key:    Key{Task: "t1", Run: 1, Gen: 1},
		Images: Images{Box: "example.test/box:absent", Desk: "example.test/desk:here", Relay: "example.test/relay:absent", Proxy: "example.test/proxy:here"},
		Note:   func(phase, detail string) { told = append(told, domain.NoteText(phase, detail)) },
	}}
	if err := d.pull(context.Background(), l.spec, parts); err != nil {
		t.Fatal(err)
	}
	if len(told) != 4 {
		t.Fatalf("told %q, want a note at the start and one at the end of the pull of each of the two images that were missing", told)
	}
	for i, image := range []string{"example.test/box:absent", "example.test/relay:absent"} {
		if want := domain.NoteText(domain.PhasePulling, image); told[2*i] != want {
			t.Errorf("note %d is %q, want %q", 2*i, told[2*i], want)
		}
		phase, detail := domain.NotePhase(told[2*i+1])
		if phase != domain.PhasePulled || !strings.HasPrefix(detail, image+" in ") || strings.Contains(told[2*i+1], ":here") {
			t.Errorf("note %d is %q, want %q in a time", 2*i+1, told[2*i+1], domain.PhasePulled+": "+image+" in ...")
		}
	}
}

// gatedDocker puts a docker on the PATH that has only the images it pulled, logs each pull to the returned file and holds
// every pull until release is called, or fails it after 60 s, so a copy the test left ends by itself. A pull of an
// image whose name holds "broken" fails.
func gatedDocker(t *testing.T) (pullLog string, release func()) {
	t.Helper()
	dir := t.TempDir()
	pullLog, gate, have := filepath.Join(dir, "pulls"), filepath.Join(dir, "gate"), filepath.Join(dir, "have")
	script := "#!/bin/sh\ncase \"$1\" in\nimage) grep -qxF -- \"$5\" " + have + " 2>/dev/null; exit $?;;\npull) echo \"$3\" >> " + pullLog + "\n" +
		"end=$(($(date +%s) + 60)); while [ ! -e " + gate + " ] && [ $(date +%s) -lt $end ]; do sleep 0.02; done\n" +
		"[ -e " + gate + " ] || { echo the test never released the pull >&2; exit 1; }\ncase \"$3\" in *broken*) echo no such image >&2; exit 1;; esac\necho \"$3\" >> " + have + ";;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var once sync.Once
	release = func() { once.Do(func() { _ = os.WriteFile(gate, nil, 0o600) }) }
	t.Cleanup(release)
	return pullLog, release
}

func pullsLogged(t *testing.T, pullLog string) []string {
	t.Helper()
	b, err := os.ReadFile(pullLog)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

func within(t *testing.T, what string, ch <-chan string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(10 * time.Second):
		t.Fatalf("no %s in 10s", what)
		return ""
	}
}

func TestAStartThatArrivesMidPullWaitsOnThatPullAndIsToldSo(t *testing.T) {
	pullLog, release := gatedDocker(t)
	d, err := New(Config{Prefix: "moorft-flight"})
	if err != nil {
		t.Fatal(err)
	}
	const box = "example.test/box:absent"
	background := make(chan error, 1)
	go func() { background <- d.Pull(context.Background(), Images{Box: box}) }()
	for len(pullsLogged(t, pullLog)) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	told := make(chan string, 4)
	l := layout{inner: netip.MustParsePrefix("10.9.0.0/24"), spec: Spec{
		Key:    Key{Task: "t1", Run: 1, Gen: 1},
		Images: Images{Box: box, Desk: box, Relay: box, Proxy: box},
		Note:   func(phase, detail string) { told <- domain.NoteText(phase, detail) },
	}}
	started := make(chan error, 1)
	go func() { started <- d.pull(context.Background(), l.spec, parts) }()
	if got, want := within(t, "note that the start waits", told), domain.NoteText(domain.PhasePulling, box); got != want {
		t.Fatalf("the start was told %q first, want %q while the pull is under way", got, want)
	}
	release()
	if got := within(t, "note that the pull ended", told); !strings.HasPrefix(got, domain.PhasePulled+": "+box+" in ") {
		t.Fatalf("the start was told %q at the end, want the image pulled and its time", got)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := <-background; err != nil {
		t.Fatal(err)
	}
	if got := pullsLogged(t, pullLog); len(got) != 1 {
		t.Fatalf("docker pulled %q, want one pull that the start and the background pull share", got)
	}
}

func TestAFailedPullNamesItsImageAndTheOthersAreStillPulled(t *testing.T) {
	pullLog, release := gatedDocker(t)
	release()
	d, err := New(Config{Prefix: "moorft-broken"})
	if err != nil {
		t.Fatal(err)
	}
	err = d.Pull(context.Background(), Images{Box: "example.test/broken:1", Desk: "example.test/desk:1", Relay: "example.test/desk:1"})
	if err == nil || !strings.Contains(err.Error(), "example.test/broken:1") || !strings.Contains(err.Error(), "no such image") {
		t.Fatalf("Pull gave %v, want an error naming the broken image and why", err)
	}
	if got := pullsLogged(t, pullLog); len(got) != 2 || got[1] != "example.test/desk:1" {
		t.Fatalf("docker pulled %q, want the broken image and then the desk image once, though two parts name it", got)
	}
}

func TestAWaitingStartLeavesWhenItsContextEndsAndThePullGoesOn(t *testing.T) {
	pullLog, release := gatedDocker(t)
	d, err := New(Config{Prefix: "moorft-leave"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Pull(ctx, Images{Box: "example.test/box:1"}) }()
	for len(pullsLogged(t, pullLog)) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("Pull returned nil after its context ended, want the context's error")
	}
	release()
	if err := d.Pull(context.Background(), Images{Box: "example.test/box:1"}); err != nil {
		t.Fatal(err)
	}
	if got := pullsLogged(t, pullLog); len(got) != 1 {
		t.Fatalf("docker pulled %q, want the one pull that went on after its first waiter left", got)
	}
}

// heldDocker is gatedDocker with one more gate: once hold is touched, each image inspect reads what is present, touches
// inspected and then waits for open before it answers.
func heldDocker(t *testing.T) (pullLog, gate, hold, inspected, open string) {
	t.Helper()
	dir := t.TempDir()
	pullLog, gate, hold, inspected, open = filepath.Join(dir, "pulls"), filepath.Join(dir, "gate"), filepath.Join(dir, "hold"), filepath.Join(dir, "inspected"), filepath.Join(dir, "open")
	have := filepath.Join(dir, "have")
	wait := func(path string) string {
		return "end=$(($(date +%s) + 60)); while [ ! -e " + path + " ] && [ $(date +%s) -lt $end ]; do sleep 0.02; done\n"
	}
	script := "#!/bin/sh\ncase \"$1\" in\nimage) grep -qxF -- \"$5\" " + have + " 2>/dev/null; had=$?\n" +
		"if [ -e " + hold + " ]; then : > " + inspected + "\n" + wait(open) + "fi\nexit $had;;\n" +
		"pull) echo \"$3\" >> " + pullLog + "\n" + wait(gate) + "[ -e " + gate + " ] || exit 1\necho \"$3\" >> " + have + ";;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() { touch(t, gate); touch(t, open) })
	return pullLog, gate, hold, inspected, open
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func appears(t *testing.T, path string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatalf("no %s in 10s", filepath.Base(path))
}

func TestAStartThatFoundItsImageMissingJustBeforeThePullOfItEndedPullsItNoSecondTime(t *testing.T) {
	pullLog, gate, hold, inspected, open := heldDocker(t)
	d, err := New(Config{Prefix: "moorft-late"})
	if err != nil {
		t.Fatal(err)
	}
	const box = "example.test/box:1"
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- d.Pull(context.Background(), Images{Box: box}) }()
	for len(pullsLogged(t, pullLog)) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	touch(t, hold)
	go func() { second <- d.Pull(context.Background(), Images{Box: box}) }()
	appears(t, inspected)
	touch(t, gate)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	touch(t, open)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := pullsLogged(t, pullLog); len(got) != 1 {
		t.Fatalf("docker pulled %q, want the one pull, since it brought the image before the second start began its own", got)
	}
}

func TestAStartWhoseContextEndedPullsNothingOfAnImageTheHostHas(t *testing.T) {
	pullLog, release := gatedDocker(t)
	release()
	const box = "example.test/box:1"
	if err := os.WriteFile(filepath.Join(filepath.Dir(pullLog), "have"), []byte(box+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{Prefix: "moorft-ended"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = d.Pull(ctx, Images{Box: box})
	for {
		d.mu.Lock()
		n := len(d.flights)
		d.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := pullsLogged(t, pullLog); len(got) != 0 {
		t.Fatalf("docker pulled %q, want no pull of an image the host has, though the start's own context ended", got)
	}
}
