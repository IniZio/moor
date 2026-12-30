package web

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// hungReleases is a release source whose files cannot be read: every read waits until the test ends.
type hungReleases struct {
	verifiedReleases
	end <-chan struct{}
}

func (h hungReleases) Signed(context.Context, string, string) (wire.Update, error) {
	<-h.end
	return wire.Update{}, errors.New("the release host never answered")
}

// lateReleases fails its first read and serves the release from then on, as a release published after the portal started.
type lateReleases struct {
	verifiedReleases
	mu    sync.Mutex
	reads int
}

func (l *lateReleases) Signed(ctx context.Context, goos, arch string) (wire.Update, error) {
	l.mu.Lock()
	l.reads++
	first := l.reads == 1
	l.mu.Unlock()
	if first {
		return wire.Update{}, errors.New("not published")
	}
	return l.verifiedReleases.Signed(ctx, goos, arch)
}

func TestTheHostsPageOfAPortalWhoseReleaseFilesHangIsDrawnAtOnceWithTheAddHostButton(t *testing.T) {
	t.Parallel()
	end := make(chan struct{})
	t.Cleanup(func() { close(end) })
	h, err := New(Config{PublicURL: installPortal, Build: installBuild, ReleaseURL: installRelease, UserHeader: "X-User"},
		Deps{RunnerReleases: hungReleases{end: end}, Machines: lineHosts{adds: new(int)}, BoxList: boxTasks})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		drawn := make(chan string, 1)
		go func() { drawn <- get(h, "/hosts", "text/html", "Mia").Body.String() }()
		select {
		case body := <-drawn:
			wantIn(t, "the page", body, `hx-post="/api/hosts"`, "Add host")
			if strings.Contains(body, "/join.sh") {
				t.Error("the page shows a line its portal cannot serve yet")
			}
		case <-time.After(time.Second):
			t.Fatal("the Hosts page waited over a second on release files that never answer")
		}
	}
}

func TestTheHostsPageShowsTheLineToPasteOnceTheReleaseThatFailedToReadIsRead(t *testing.T) {
	t.Parallel()
	rel := &lateReleases{verifiedReleases: verifiedReleases{sum: sumOf([]byte("runner"))}}
	h, err := New(Config{PublicURL: installPortal, Build: installBuild, ReleaseURL: installRelease, UserHeader: "X-User"},
		Deps{RunnerReleases: rel, Machines: lineHosts{adds: new(int)}, BoxList: boxTasks})
	if err != nil {
		t.Fatal(err)
	}
	if body := get(h, "/hosts", "text/html", "Mia").Body.String(); strings.Contains(body, "/join.sh") {
		t.Error("the page shows the line while its release could not be read")
	}
	line := "curl -fsSL " + installPortal + "/join.sh | sh"
	if body := get(h, "/hosts", "text/html", "Mia").Body.String(); !strings.Contains(body, line) {
		t.Errorf("the page after the release was read has no %q", line)
	}
}
