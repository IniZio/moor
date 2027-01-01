package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/runner"
)

func TestAUnitQuotesEveryArgumentSoSystemdReadsThemBack(t *testing.T) {
	u := unit{name: "moor-runner-m-1.service", description: "moor runner m-1", argv: []string{"/opt/my runner/runner", "-key", "/home/a b/k%d$HOME\"q\\.key"}}
	text := u.text()
	want := `ExecStart="/opt/my runner/runner" "-key" "/home/a b/k%%d$$HOME\"q\\.key"`
	if !strings.Contains(text, want) {
		t.Fatalf("unit text:\n%s\nwant the line %s", text, want)
	}
	for _, line := range []string{"Restart=on-failure", "WantedBy=default.target", "Description=moor runner m-1"} {
		if !strings.Contains(text, line) {
			t.Errorf("the unit lacks %q:\n%s", line, text)
		}
	}
}

func TestAUnitNameIsMadeOnlyFromAnIDThatCannotLeaveTheUnitFolder(t *testing.T) {
	if _, err := unitFor("/x/runner", options{id: "../../etc/x"}); err == nil {
		t.Error("an id with slashes made a unit")
	}
	u, err := unitFor("/x/runner", options{id: "m-abc.1", portal: "wss://p/runner/link", keyFile: "/k"})
	if err != nil || u.name != "moor-runner-m-abc.1.service" {
		t.Fatalf("unit = %+v, %v", u, err)
	}
}

func TestAUnitKeepsTheFlagThatLeavesOldImagesAlone(t *testing.T) {
	o := options{id: "m-1", portal: "wss://p/runner/link", keyFile: "/k"}
	if u, err := unitFor("/x/runner", o); err != nil || strings.Contains(strings.Join(u.argv, " "), "-keep-old-images") {
		t.Fatalf("a unit with no such option has %q, %v, want no flag", u.argv, err)
	}
	o.keepImages = true
	if u, err := unitFor("/x/runner", o); err != nil || !strings.Contains(strings.Join(u.argv, " "), "-keep-old-images") {
		t.Fatalf("the unit has %q, %v, want the flag kept so a restart does not start removing images", u.argv, err)
	}
}

func TestAUnitReadsBackAsTheOptionsItWasMadeFrom(t *testing.T) {
	for name, o := range map[string]options{
		"plain":   {id: "m-1", portal: "wss://p/runner/link", keyFile: "/k", prefix: "moor", slots: 1, cloneURL: runner.DefaultCloneURL},
		"awkward": {id: "m-2", portal: "wss://p/runner/link", keyFile: "/home/a b/k%d$HOME\"q\\.key", prefix: "px", slots: 3, cloneURL: "git@{host}:{path}.git", keepImages: true},
	} {
		u, err := unitFor("/opt/my runner/runner", o)
		if err != nil {
			t.Fatal(err)
		}
		words, err := execWords(strings.SplitN(strings.SplitN(u.text(), "ExecStart=", 2)[1], "\n", 2)[0])
		if err != nil || strings.Join(words, "\x00") != strings.Join(u.argv, "\x00") {
			t.Fatalf("%s: words %q, %v, want %q", name, words, err, u.argv)
		}
		got, err := optionsOf(words)
		if err != nil || got.id != o.id || got.portal != o.portal || got.keyFile != o.keyFile || got.prefix != o.prefix || got.slots != o.slots || got.cloneURL != o.cloneURL || got.keepImages != o.keepImages {
			t.Fatalf("%s: options %+v, %v, want %+v", name, got, err, o)
		}
	}
}

func TestSameRunnerIsTheRunningUnitOfThatPortalAlone(t *testing.T) {
	dir := t.TempDir()
	svc := userService{dir: dir}
	for _, o := range []options{
		{id: "m-1", portal: "wss://p/runner/link", keyFile: "/k1", prefix: "moor", slots: 2, cloneURL: runner.DefaultCloneURL, images: docker.Images{Box: "b:1"}},
		{id: "m-2", portal: "wss://other/runner/link", keyFile: "/k2", prefix: "moor", slots: 1, cloneURL: runner.DefaultCloneURL},
	} {
		u, _ := unitFor("/x/runner", o)
		if err := os.WriteFile(filepath.Join(dir, u.name), []byte(u.text()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, ok := svc.sameRunner([]string{"moor-runner-m-2.service", "moor-runner-m-1.service"}, "wss://p/runner/link")
	if !ok || got.id != "m-1" || got.keyFile != "/k1" || got.slots != 2 || got.images != (docker.Images{}) {
		t.Fatalf("got %+v, %v, want m-1 with its key and slots and no images", got, ok)
	}
	if _, ok := svc.sameRunner([]string{"moor-runner-m-1.service"}, "wss://else/runner/link"); ok {
		t.Error("a unit of another portal was taken as the same")
	}
	if _, ok := svc.sameRunner(nil, "wss://p/runner/link"); ok {
		t.Error("a unit that does not run was taken")
	}
}

type recordedCtl struct {
	calls   []string
	failOn  string
	lingers int
}

func (c *recordedCtl) ctl(_ context.Context, args ...string) error {
	c.calls = append(c.calls, strings.Join(args, " "))
	if c.failOn != "" && args[0] == c.failOn {
		return errors.New("no bus")
	}
	return nil
}

func (c *recordedCtl) linger(context.Context) error { c.lingers++; return nil }

func installOnce(t *testing.T, svc userService, u unit) string {
	t.Helper()
	got, err := svc.Install(context.Background(), u)
	if err != nil || got.Path != filepath.Join(svc.dir, u.name) || !got.Persistent {
		t.Fatalf("install = %+v, %v", got, err)
	}
	b, err := os.ReadFile(got.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallWritesTheUnitStartsItAndRepeatsWithoutChange(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "systemd", "user")
	rec := &recordedCtl{}
	svc := userService{dir: dir, ctl: rec.ctl, linger: rec.linger}
	u := unit{name: "moor-runner-m-1.service", description: "d", argv: []string{"/x/runner", "-id", "m-1"}}
	first := installOnce(t, svc, u)
	if again := installOnce(t, svc, u); again != first {
		t.Fatal("a repeat changed the unit file")
	}
	want := "show-environment|daemon-reload|enable moor-runner-m-1.service|restart moor-runner-m-1.service"
	if got := strings.Join(rec.calls[:4], "|"); got != want || len(rec.calls) != 8 || rec.lingers != 2 {
		t.Fatalf("systemctl calls %q, %d lingers", rec.calls, rec.lingers)
	}
}

func TestAHostWithNoUserManagerIsTold(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "user")
	rec := &recordedCtl{failOn: "show-environment"}
	_, err := userService{dir: dir, ctl: rec.ctl, linger: rec.linger}.Install(context.Background(), unit{name: "moor-runner-m-1.service", argv: []string{"/x"}})
	if !errors.Is(err, errNoService) {
		t.Fatalf("err = %v, want errNoService", err)
	}
	if _, statErr := os.Stat(dir); statErr == nil {
		t.Error("a host without a user manager got a unit folder")
	}
}
