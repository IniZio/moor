package domain_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnOpenedCopyIsNotedWithItsRepositoryItsTimeAndItsSize(t *testing.T) {
	for name, c := range map[string]struct {
		opened domain.CopyOpened
		want   string
	}{
		"as the proxy reports it": {domain.CopyOpened{Took: 41 * time.Second, Bytes: 222298112}, "copy of acme/shop ready in 41 s, 212 MB"},
		"a short, small copy":     {domain.CopyOpened{Took: 800 * time.Millisecond, Bytes: 300 << 10}, "copy of acme/shop ready in 0.8 s, under 1 MB"},
		"a long, large copy":      {domain.CopyOpened{Took: 3*time.Minute + 5*time.Second, Bytes: 3 << 30}, "copy of acme/shop ready in 3 min 5 s, 3.0 GB"},
	} {
		if got := c.opened.Note(armShop); got != c.want {
			t.Errorf("%s: note %q, want %q", name, got, c.want)
		}
	}
}
