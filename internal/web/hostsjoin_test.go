package web

import (
	"context"
	"errors"
	"strings"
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

func TestTheHostsPageOfAPortalWhoseReleaseFilesHangShowsTheLineToPasteAtOnceFromTheFirstLoad(t *testing.T) {
	t.Parallel()
	end := make(chan struct{})
	t.Cleanup(func() { close(end) })
	h, err := New(Config{PublicURL: installPortal, Build: installBuild, ReleaseURL: installRelease, UserHeader: "X-User"},
		Deps{RunnerReleases: hungReleases{end: end}, Machines: lineHosts{adds: new(int)}, BoxList: boxTasks})
	if err != nil {
		t.Fatal(err)
	}
	line := "curl -fsSL " + installPortal + "/join.sh | sh"
	for range 2 {
		drawn := make(chan string, 1)
		go func() { drawn <- get(h, "/hosts", "text/html", "Mia").Body.String() }()
		select {
		case body := <-drawn:
			wantIn(t, "the page", body, line, "Add host")
			if strings.Contains(body, `hx-post="/api/hosts"`) {
				t.Error("the Add host button asks the portal for a host")
			}
		case <-time.After(time.Second):
			t.Fatal("the Hosts page waited over a second on release files that never answer")
		}
	}
}
