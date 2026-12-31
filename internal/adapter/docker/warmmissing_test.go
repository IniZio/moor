package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWarmStateWithNoImageOrNoGoldenVolumeOnTheHostIsToldAsMissing(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1 $2 $5\" in\n*\" inspect \"*absent*) exit 1;;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	d, err := New(Config{Prefix: "moorft-warmgone"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		w    domain.WarmState
		gone bool
	}{
		{domain.WarmState{Key: "k1", Image: "moor-warm:absent", Volume: "moor-warm-k1"}, true},
		{domain.WarmState{Key: "k2", Image: "moor-warm:k2", Volume: "moor-warm-absent"}, true},
		{domain.WarmState{Key: "k3", Image: "moor-warm:k3", Volume: "moor-warm-k3"}, false},
	} {
		s := Spec{Key: Key{Task: "t1", Run: 1, Gen: 1}, Images: Images{Box: "example.test/box:here"}, Warm: &c.w}
		if err := d.pull(context.Background(), s, nil); errors.Is(err, domain.ErrWarmMissing) != c.gone {
			t.Errorf("%s: the pull gave %v, want missing %v", c.w.Key, err, c.gone)
		}
	}
}
