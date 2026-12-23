package proxy_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

// lockedBuffer is a log the proxy's goroutines write to together.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p) //nolint:wrapcheck // the test's own buffer
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// neverSeeds is a shadow whose copy never finishes until its context ends.
func neverSeeds(ctx context.Context, _ domain.Copy, _ func(context.Context) (string, error), _ proxy.CopyStore) (proxy.Shadow, int64, error) {
	<-ctx.Done()
	return nil, 0, fmt.Errorf("the copy: %w", ctx.Err())
}

// A Try's first fetch whose shadow does not finish copying within the proxy's limit fails then, saying why in a
// sentence git shows, and the proxy logs how long the copy took.
func TestASeedPastItsLimitFailsTheFetchWithASentence(t *testing.T) {
	var logs lockedBuffer
	g, _ := readOnlyRig(t, func(c *proxy.Config) { c.Shadow, c.Log = neverSeeds, slog.New(slog.NewTextHandler(&logs, nil)) })
	proxy.SetShadowLimit(g.p, 50*time.Millisecond)
	start := time.Now()
	code, got := g.sendTo(t, http.MethodGet, "https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack", nil)
	if took := time.Since(start); code != http.StatusBadGateway || !strings.Contains(got, "copying example-org/shop-web from GitHub took longer than 50ms") || took > 5*time.Second {
		t.Errorf("%d %q after %s, want a 502 naming the limit at once", code, got, took)
	}
	if line := logs.String(); !strings.Contains(line, "shadow seeded") || !strings.Contains(line, "took=") {
		t.Errorf("the proxy logged %q, want the seed and how long it took", line)
	}
}
