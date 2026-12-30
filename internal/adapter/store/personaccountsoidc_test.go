package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A database that signed people in through GitHub until it moved to OpenID holds people rows keyed github.com/<id>.
// After the move the same human is their email. Connecting their own GitHub account must link it to that email.
func TestLiveShapedBackfillLeavesTheOpenIDPersonAbleToConnectTheirOwnGitHub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := migratedAfterPeople(t, "INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('github.com', '1234', 'kai', 'Kai', now() - interval '20 days')")
	who, _, _ := s.PersonOf(ctx, kai)
	t.Logf("after the migration GitHub 1234 belongs to %q (Kind forge=%v)", who, who.Kind() == domain.PersonForge)
	err := s.Link(ctx, kai, "kai@example.com", time.Now())
	t.Logf("kai@example.com connects GitHub 1234: %v", err)
	if errors.Is(err, domain.ErrAccountTaken) {
		t.Logf("kai@example.com disconnects it: %v", s.Unlink(ctx, "kai@example.com", kai))
		t.Fatalf("the OpenID person cannot connect their own GitHub account: it stays with %q, a person no OpenID sign-in resolves to", who)
	}
	if err != nil {
		t.Fatal(err)
	}
	if who, _, _ := s.PersonOf(ctx, kai); who != "kai@example.com" {
		t.Fatalf("GitHub 1234 is %q, want kai@example.com", who)
	}
}
