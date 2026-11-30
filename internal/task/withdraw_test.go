package task_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func withdrawing(digest string, w ...domain.Withdrawal) task.PublishInput {
	return task.PublishInput{Line: "ok", EntryURL: "https://pages.example/{version}", Digest: digest, Page: []byte("page " + digest), Withdraw: w}
}

// publishedRow is the published row of version n.
func publishedRow(t *testing.T, rows []domain.EventRow, n int) domain.PublishedData {
	t.Helper()
	for _, r := range rows {
		var p domain.PublishedData
		if r.Kind == domain.KindPublished && json.Unmarshal(r.Data, &p) == nil && p.Version == n {
			return p
		}
	}
	t.Fatalf("no published row for version %d", n)
	return domain.PublishedData{}
}

func TestANewVersionWithdrawsAnEarlierOneAndSaysSoInItsRow(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d1")))
	reason := domain.Withdrawal{Version: 1, Reason: "it showed part of a token"}
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d2", reason)))
	versions, _ := h.mem.Versions(h.ctx(), id)
	if len(versions) != 2 || versions[0].WithdrawnBy != 2 || versions[0].WithdrawReason != reason.Reason || versions[0].WithdrawnAt.IsZero() {
		t.Fatalf("versions = %+v", versions)
	}
	var gone *domain.WithdrawnError
	if _, err := h.mem.Page(h.ctx(), id, 1); !errors.As(err, &gone) {
		t.Errorf("page 1 after its withdrawal: %v", err)
	}
	if got := publishedRow(t, h.mem.Events(id), 2).Withdrew; !slices.Equal(got, []domain.Withdrawal{reason}) {
		t.Errorf("the row of version 2 withdrew %+v", got)
	}
}

func TestWithdrawingAWithdrawnVersionChangesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d1")))
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d2", domain.Withdrawal{Version: 1, Reason: "first"})))
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d3", domain.Withdrawal{Version: 1, Reason: "again"}, domain.Withdrawal{Version: 2, Reason: "wrong claim"})))
	again := h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d3", domain.Withdrawal{Version: 1, Reason: "again"}, domain.Withdrawal{Version: 2, Reason: "wrong claim"})))
	if len(again.Events) != 0 {
		t.Errorf("a repeated publish wrote %v", kinds(again.Events))
	}
	versions, _ := h.mem.Versions(h.ctx(), id)
	if versions[0].WithdrawnBy != 2 || versions[0].WithdrawReason != "first" || versions[1].WithdrawnBy != 3 {
		t.Fatalf("versions = %+v", versions)
	}
	want := []domain.Withdrawal{{Version: 2, Reason: "wrong claim"}}
	if got := publishedRow(t, h.mem.Events(id), 3).Withdrew; !slices.Equal(got, want) {
		t.Errorf("the row of version 3 withdrew %+v, want only the version it took back", got)
	}
}

func TestAWithdrawalNamesAnEarlierVersionAndAReason(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d1")))
	for name, w := range map[string]domain.Withdrawal{
		"the version it makes": {Version: 2, Reason: "r"},
		"a later version":      {Version: 3, Reason: "r"},
		"version zero":         {Version: 0, Reason: "r"},
		"no reason":            {Version: 1, Reason: " "},
	} {
		if _, err := h.svc.Publish(h.ctx(), id, withdrawing("d2", w)); !errors.Is(err, task.ErrBadInput) {
			t.Errorf("%s: %v, want a bad input", name, err)
		}
	}
	if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 1 || versions[0].WithdrawnBy != 0 {
		t.Errorf("a refused withdrawal left %+v", versions)
	}
}
