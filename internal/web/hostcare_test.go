package web

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func careRows(t *testing.T, ms ...domain.Machine) string {
	t.Helper()
	var b bytes.Buffer
	if err := machineRows(machineViews(ms, "", nil, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestHostCareOfflineRowNamesTheLogAndRestartCommandsOfItsUnit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	html := careRows(t,
		domain.Machine{ID: "m-lost", Name: "lost", PubKey: []byte("k")},
		domain.Machine{ID: "m-live", Name: "live", PubKey: []byte("k"), Holder: "r", HeardAt: now})
	for _, want := range []string{"On the host, see why:", "journalctl --user -u moor-runner-m-lost.service -n 50", "systemctl --user restart moor-runner-m-lost.service"} {
		if !strings.Contains(html, want) {
			t.Errorf("offline row lacks %q", want)
		}
	}
	if strings.Contains(html, "moor-runner-m-live") {
		t.Errorf("an online row names a runner unit")
	}
}

func TestHostCareShellHostIsWarned(t *testing.T) {
	t.Parallel()
	m := domain.Machine{ID: "m-sh", Name: "sh", PubKey: []byte("k"), Holder: "r", HeardAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), Can: &domain.HostFacts{UserManager: false}}
	if html := careRows(t, m); !strings.Contains(html, "Runs in a shell: it stops when the shell closes and does not update itself.") {
		t.Errorf("a host without a user manager shows no warning")
	}
	m.Can = &domain.HostFacts{UserManager: true}
	if html := careRows(t, m); strings.Contains(html, "Runs in a shell") {
		t.Errorf("a host with a user manager shows the shell warning")
	}
}

func TestUpdateTextNoServiceManagerSaysUpdateByHand(t *testing.T) {
	t.Parallel()
	got := updateText(domain.MachineUpdate{State: domain.UpdateRefused, Build: "1.2", Reason: domain.RunnerNoService})
	if !strings.Contains(got, "Update by hand: stop the runner and paste the Add host line again.") {
		t.Errorf("updateText = %q", got)
	}
}
