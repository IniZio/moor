package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAJoiningMachineListsAboveOfflineAndRevokedOnesAndTheRestKeepTheirOrder(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	revoked := now.Add(-time.Hour)
	ms := []domain.Machine{
		{ID: "gone", Name: "gone", PubKey: []byte("k"), RevokedAt: revoked},
		{ID: "lost", Name: "lost", PubKey: []byte("k")},
		{ID: "new", JoinExpiresAt: now.Add(time.Minute)},
		{ID: "live", Name: "live", PubKey: []byte("k"), Holder: "r", HeardAt: now},
	}
	var got []string
	for _, v := range machineViews(ms, "", nil, now) {
		got = append(got, v.ID+":"+v.Class)
	}
	if len(got) != 4 || got[0] != "new:joining" || got[1] != "live:online" || got[2] != "gone:revoked" || got[3] != "lost:offline" {
		t.Errorf("order = %v, want joining, live, then the rest in their order", got)
	}
}
