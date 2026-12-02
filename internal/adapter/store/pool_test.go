package store

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

func maxConns(t *testing.T, dsn string, cap int32) int32 {
	t.Helper()
	s, err := OpenIn(context.Background(), dsn, pgtest.Name(t), cap)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(s.Close)
	return s.pool.Config().MaxConns
}

func TestAPoolFromAURLWithoutAMaxHasTheCap(t *testing.T) {
	if got := freshStore(t).pool.Config().MaxConns; got != DefaultMaxConns {
		t.Errorf("Open: max conns %d, want %d", got, DefaultMaxConns)
	}
	if got := maxConns(t, pgtest.BaseDSN(t), 3); got != 3 {
		t.Errorf("OpenIn with 3: max conns %d, want 3", got)
	}
}

func TestAPoolClosesConnectionsIdleAMinute(t *testing.T) {
	if got := freshStore(t).pool.Config().MaxConnIdleTime; got != MaxConnIdle {
		t.Errorf("max idle %v, want %v", got, MaxConnIdle)
	}
}

func TestAPoolKeepsTheMaxItsURLNames(t *testing.T) {
	dsn := pgtest.BaseDSN(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if got := maxConns(t, dsn+sep+"pool_max_conns=17", 3); got != 17 {
		t.Errorf("max conns %d, want the url's 17", got)
	}
}
