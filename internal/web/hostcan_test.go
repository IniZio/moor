package web

import (
	"bytes"
	"context"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const olderRunner = "This host's runner is older and does not report what it can do."

func hostRowHTML(t *testing.T, m domain.Machine, now time.Time) string {
	t.Helper()
	var buf bytes.Buffer
	if err := machineRows([]machineRowView{machineViewOf(m, "", nil, now)}).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	return html.UnescapeString(buf.String())
}

func TestAHostRowListsWhatItCanDoWithTheLacksThatStopEveryTaskFirst(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	f := domain.HostFacts{Docker: "", KVM: false, Tun: true, Processors: 4, CPUFloor: 2, UserManager: true, Linger: false}
	m := domain.Machine{ID: "h1", Name: "devbox", PubKey: []byte("k"), Holder: "r", HeardAt: now, Can: &f}
	got := hostRowHTML(t, m, now)
	kvm, docker, linger := strings.Index(got, "/dev/kvm is missing"), strings.Index(got, "Docker answers for this user"), strings.Index(got, "linger is off")
	if kvm < 0 || docker < 0 || linger < 0 {
		t.Fatalf("the row lacks a line of the check (kvm %d, docker %d, linger %d): %s", kvm, docker, linger, got)
	}
	if kvm > docker || kvm > linger {
		t.Errorf("the lack that stops every task is not first: kvm %d, docker %d, linger %d", kvm, docker, linger)
	}
	if strings.Contains(got, olderRunner) {
		t.Errorf("a host that reports facts says its runner is older: %s", got)
	}
}

func TestAHostThatLinkedWithNoFactsSaysItsRunnerIsOlderAndOneThatNeverLinkedSaysNothing(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	linked := hostRowHTML(t, domain.Machine{ID: "h1", Name: "old", PubKey: []byte("k"), Holder: "r", HeardAt: now}, now)
	if !strings.Contains(linked, olderRunner) {
		t.Errorf("a host with no facts lacks the older-runner sentence: %s", linked)
	}
	joining := hostRowHTML(t, domain.Machine{ID: "h2", JoinExpiresAt: now.Add(time.Minute)}, now)
	if strings.Contains(joining, olderRunner) || strings.Contains(joining, "Docker") {
		t.Errorf("a host that has not joined says what it can do: %s", joining)
	}
}
