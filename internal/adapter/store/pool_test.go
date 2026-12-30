package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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
	t.Parallel()
	if got := freshStore(t).pool.Config().MaxConns; got != DefaultMaxConns {
		t.Errorf("Open: max conns %d, want %d", got, DefaultMaxConns)
	}
	if got := maxConns(t, pgtest.BaseDSN(t), 3); got != 3 {
		t.Errorf("OpenIn with 3: max conns %d, want 3", got)
	}
}

func TestAPoolClosesConnectionsIdleAMinute(t *testing.T) {
	t.Parallel()
	if got := freshStore(t).pool.Config().MaxConnIdleTime; got != MaxConnIdle {
		t.Errorf("max idle %v, want %v", got, MaxConnIdle)
	}
}

func TestAPoolKeepsTheMaxItsURLNames(t *testing.T) {
	t.Parallel()
	dsn := pgtest.BaseDSN(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if got := maxConns(t, dsn+sep+"pool_max_conns=17", 3); got != 17 {
		t.Errorf("max conns %d, want the url's 17", got)
	}
}

// roleLimit is the team database role's connection limit, and rolloutPods how many pods hold a pool while the chart's
// two replicas roll: the second new pod starts while an old one still drains.
const (
	roleLimit   = 20
	rolloutPods = 4
)

func TestARollingUpdatesPoolsFitTheRoleLimitAtTheirCap(t *testing.T) {
	t.Parallel()
	dsn := limitedRole(t, roleLimit)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for pod := range rolloutPods {
		cfg, err := poolConfig(dsn, "", DefaultMaxConns)
		if err != nil {
			t.Fatal(err)
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		for n := range cfg.MaxConns {
			conn, err := pool.Acquire(ctx)
			if err != nil {
				t.Fatalf("pod %d, connection %d of %d: %v", pod+1, n+1, cfg.MaxConns, err)
			}
			t.Cleanup(conn.Release)
		}
	}
}

// limitedRole makes a login role that may hold limit connections, dropped when the test ends, and returns its DSN.
func limitedRole(t *testing.T, limit int) string {
	t.Helper()
	base := pgtest.BaseDSN(t)
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	role, password := "r_"+hex.EncodeToString(suffix), hex.EncodeToString(suffix)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
		_ = admin.Close(context.Background())
	})
	if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD '"+password+"' CONNECTION LIMIT "+strconv.Itoa(limit)); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}
