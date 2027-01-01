package main

import "testing"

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
