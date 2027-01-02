package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGrowDiskAlignsAnExplicitSize(t *testing.T) {
	disk := filepath.Join(t.TempDir(), "d")
	if err := os.WriteFile(disk, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := growDisk(disk, 3*4096+100, 0); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(disk); st.Size() != 3*4096 {
		t.Errorf("size %d, want %d", st.Size(), 3*4096)
	}
}

func TestDropCacheKeepsTheFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dropCache(p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "snapshot" {
		t.Errorf("got %q", b)
	}
}

func TestDiskTarget(t *testing.T) {
	const gib = int64(1) << 30
	for _, c := range []struct {
		name           string
		free, existing int64
		want           int64
	}{
		{"fits with headroom", 20 * gib, gib, 19 * gib},
		{"rounds down to MiB", 1000<<20 + 12345, 0, 950 << 20},
		{"never shrinks", 2 * gib, 5 * gib, 5 * gib},
		{"empty volume keeps existing", 0, gib, gib},
	} {
		if got := diskTarget(c.free, c.existing); got != c.want {
			t.Errorf("%s: diskTarget(%d, %d) = %d, want %d", c.name, c.free, c.existing, got, c.want)
		}
	}
}
