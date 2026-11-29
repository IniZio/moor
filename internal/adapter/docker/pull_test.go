package docker

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if err := d.pull(context.Background(), l, parts); err != nil {
		t.Fatal(err)
	}
	if len(told) != 2 {
		t.Fatalf("told %q, want one note for each of the two images that were missing", told)
	}
	for i, image := range []string{"example.test/box:absent", "example.test/relay:absent"} {
		phase, detail := domain.NotePhase(told[i])
		if phase != domain.PhasePulled || !strings.HasPrefix(detail, image+" in ") || strings.Contains(told[i], ":here") {
			t.Errorf("note %d is %q, want %q in a time", i, told[i], domain.PhasePulled+": "+image+" in ...")
		}
	}
}
