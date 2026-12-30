package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// BlockedStore is the calls the settings logic makes on blocked requests.
type BlockedStore interface {
	RecordBlocked(ctx context.Context, h domain.BlockedHit) error
	// BlockedRequests lists the task's rows, oldest first.
	BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error)
	// BlockedRequest returns domain.ErrNotFound for an id no row has.
	BlockedRequest(ctx context.Context, id domain.BlockedID) (domain.BlockedRequest, error)
	// DecideBlocked decides every row of ids, domain.ErrNotFound when one is not there.
	DecideBlocked(ctx context.Context, ids []domain.BlockedID, d domain.Decision, by string, at time.Time) error
}

// RunBlocked runs the blocked request cases on a fresh store.
func RunBlocked(t *testing.T, fresh func(t *testing.T) BlockedStore) {
	t.Helper()
	t.Run("a repeat counts on one row", func(t *testing.T) {
		t.Parallel()
		blockedCounts(t, fresh(t))
	})
	t.Run("a decision is kept", func(t *testing.T) {
		t.Parallel()
		blockedDecision(t, fresh(t))
	})
	t.Run("the resource and the grant are kept", func(t *testing.T) {
		t.Parallel()
		blockedGrant(t, fresh(t))
	})
}

func blockedGrant(t *testing.T, s BlockedStore) {
	clone := domain.BlockedHit{
		Task: "1", Proxy: domain.DeskProxy, Host: "github.com", Port: 443, Method: domain.CloneMethod, Path: "/example-org/docs-site",
		Reason: domain.DenyForge, Resource: domain.ResourceForge, Grant: "read", At: blockedAt,
	}
	host := blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", blockedAt)
	host.Resource, host.Grant = domain.ResourceHost, "fonts.example.com"
	record(t, s, clone, host)
	got, err := s.BlockedRequests(context.Background(), "1")
	if err != nil || len(got) != 2 {
		t.Fatalf("task 1 has %+v %v", got, err)
	}
	if got[0].Resource != domain.ResourceForge || got[0].Grant != "read" || got[0].Method != domain.CloneMethod || got[1].Resource != domain.ResourceHost || got[1].Grant != "fonts.example.com" {
		t.Fatalf("the rows are %+v and %+v, want forge read and host fonts.example.com", got[0], got[1])
	}
}

var blockedAt = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func blockedHit(task domain.TaskID, proxy domain.ProxyKind, host string, method domain.Method, at time.Time) domain.BlockedHit {
	return domain.BlockedHit{
		Task: task, Proxy: proxy, Host: host, Port: 443, Method: method, Path: "/css", Rule: "fonts", Entry: string(method) + " /css",
		Reason: domain.DenyRequest, Detail: "", At: at,
	}
}

func record(t *testing.T, s BlockedStore, hits ...domain.BlockedHit) {
	t.Helper()
	for _, h := range hits {
		if err := s.RecordBlocked(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
}

func blockedCounts(t *testing.T, s BlockedStore) {
	later := blockedAt.Add(time.Minute)
	record(t, s,
		blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", blockedAt),
		blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", later),
		blockedHit("1", domain.BoxProxy, "fonts.example.com", "POST", later),
		blockedHit("1", domain.DeskProxy, "fonts.example.com", "GET", later),
		blockedHit("2", domain.BoxProxy, "fonts.example.com", "GET", later),
	)
	other := blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", later)
	other.Path, other.Entry = "/js", "GET /js"
	merge := blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", later)
	merge.Reason, merge.Entry, merge.Detail = domain.DenyMerge, "", "merging is not allowed from a task"
	record(t, s, other, merge)
	got, err := s.BlockedRequests(context.Background(), "1")
	if err != nil || len(got) != 5 {
		t.Fatalf("task 1 has %d rows: %+v %v", len(got), got, err)
	}
	if got[4].Detail != merge.Detail || got[4].Reason != domain.DenyMerge || got[3].Path != "/js" {
		t.Fatalf("the path and detail rows are %+v and %+v", got[3], got[4])
	}
	first := got[0]
	if first.Request() != "fonts.example.com GET /css" || first.Rule != "fonts" || first.Entry != "GET /css" || first.Proxy != domain.BoxProxy || first.Count != 2 ||
		!first.FirstAt.Equal(blockedAt) || !first.LastAt.Equal(later) || first.Decision != domain.Undecided {
		t.Fatalf("the repeated row is %+v", first)
	}
	one, err := s.BlockedRequest(context.Background(), first.ID)
	if err != nil || one.ID != first.ID || one.Task != "1" {
		t.Fatalf("by id: %+v %v", one, err)
	}
	if _, err := s.BlockedRequest(context.Background(), first.ID+1000); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown id: %v", err)
	}
}

func blockedDecision(t *testing.T, s BlockedStore) {
	record(t, s, blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", blockedAt))
	got, _ := s.BlockedRequests(context.Background(), "1")
	if err := s.DecideBlocked(context.Background(), []domain.BlockedID{got[0].ID}, domain.Allowed, "Mia", blockedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	record(t, s, blockedHit("1", domain.BoxProxy, "fonts.example.com", "GET", blockedAt.Add(2*time.Hour)))
	got, _ = s.BlockedRequests(context.Background(), "1")
	b := got[0]
	if b.Decision != domain.Allowed || b.DecidedBy != "Mia" || !b.DecidedAt.Equal(blockedAt.Add(time.Hour)) || b.Count != 2 {
		t.Fatalf("after a decision and a late repeat the row is %+v", b)
	}
	if err := s.DecideBlocked(context.Background(), []domain.BlockedID{b.ID, b.ID + 1000}, domain.Dismissed, "Mia", blockedAt); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deciding an unknown id: %v", err)
	}
}
