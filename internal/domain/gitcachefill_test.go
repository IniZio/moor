package domain_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestARefreshMayTakeThreeTimesItsFirstFillWithinTheFillBound(t *testing.T) {
	lim := domain.GitCacheLimits{FillBound: 30 * time.Minute, FillStall: time.Minute}
	for _, c := range []struct {
		name  string
		first float64
		want  time.Duration
	}{
		{"a first fill", 0, 30 * time.Minute},
		{"a refresh of a mirror first filled in 55.5 s", 55.5, 166500 * time.Millisecond},
		{"a refresh of a quick mirror gets two stall windows", 10, 2 * time.Minute},
		{"a refresh of a slow mirror keeps to the fill bound", 1200, 30 * time.Minute},
	} {
		if got := lim.FillLimit(c.first); got != c.want {
			t.Errorf("%s may take %s, want %s", c.name, got, c.want)
		}
	}
	if got := (domain.GitCacheLimits{}).FillLimit(55.5); got != 0 {
		t.Errorf("with no fill bound a refresh may take %s, want no limit", got)
	}
}
