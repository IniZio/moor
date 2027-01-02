package docker

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func boxMemoryOn(t *testing.T, total, reserve int64) int64 {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho " + strconv.FormatInt(total, 10) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	d, err := New(Config{Prefix: "moorft-reserve", BoxReserve: reserve})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.boxMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestABoxGetsHalfASharedMachineAndAllButTheReserveOfItsOwn(t *testing.T) {
	const gi = int64(1) << 30
	for _, c := range []struct{ total, reserve, want int64 }{
		{16 * gi, 0, 8 * gi},
		{16 * gi, 2 * gi, 14 * gi},
		{2 * gi, 2 * gi, gi},
	} {
		if got := boxMemoryOn(t, c.total, c.reserve); got != c.want {
			t.Errorf("a Box on %d bytes with %d kept gets %d, want %d", c.total, c.reserve, got, c.want)
		}
	}
}
