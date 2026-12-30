package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func openedThread(t *testing.T, s *Store, taskID string) {
	t.Helper()
	ctx, at := context.Background(), time.Unix(1_800_000_000, 0)
	if _, err := s.Save(ctx, domain.TaskWrite{Task: newTask(taskID, "r"+domain.Revision(taskID)), Create: true, Events: []domain.EventRow{{Task: domain.TaskID(taskID), Seq: 1, At: at, Kind: domain.KindNote}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenThread(ctx, slackThread, waitingOn("kai@example.com"), at); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.StartThread(ctx, slackThread, domain.TaskID(taskID)); err != nil || !ok {
		t.Fatalf("StartThread = %v, %v", ok, err)
	}
}

// claimedAtOnce has n callers claim the thread's status at once and counts the claims that won.
func claimedAtOnce(t *testing.T, s *Store, n int) int32 {
	t.Helper()
	var won atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			ok, err := s.ClaimStatus(context.Background(), slackThread)
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	return won.Load()
}

// Of any number of callers at once, one takes the right to post a thread's status, and the message it posted is kept
// for the edit at the end.
func TestOneOfManyClaimsOfAThreadsStatusWinsAndItsTimestampIsKept(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	openedThread(t, s, "1")
	if n := claimedAtOnce(t, s, 8); n != 1 {
		t.Fatalf("%d claims won, want one", n)
	}
	if got, err := s.ThreadStatus(ctx, slackThread); err != nil || got != domain.StatusPosting {
		t.Errorf("status %q %v, want it marked as being posted", got, err)
	}
	if ok, err := s.KeepStatus(ctx, slackThread, "1800000000.000500"); err != nil || !ok {
		t.Fatalf("KeepStatus = %v, %v", ok, err)
	}
	if again, err := s.ClaimStatus(ctx, slackThread); err != nil || again {
		t.Errorf("a claim after the post won again: %v %v", again, err)
	}
	key, ref, found, err := s.ThreadOfTask(ctx, "1")
	if err != nil || !found || key != slackThread || ref != "1800000000.000500" {
		t.Errorf("ThreadOfTask = %+v %q %v %v, want the thread and the timestamp kept", key, ref, found, err)
	}
}

// A timestamp is kept only for the claim that posted it, so a late or repeated keep never overwrites a message.
func TestAStatusTimestampIsKeptOnlyOnceAndOnlyAfterAClaim(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	openedThread(t, s, "1")
	if ok, err := s.KeepStatus(ctx, slackThread, "1.1"); err != nil || ok {
		t.Errorf("a keep with no claim kept it: %v %v", ok, err)
	}
	if ok, _ := s.ClaimStatus(ctx, slackThread); !ok {
		t.Fatal("no claim")
	}
	if ok, _ := s.KeepStatus(ctx, slackThread, "2.2"); !ok {
		t.Fatal("the first keep did not keep")
	}
	if ok, err := s.KeepStatus(ctx, slackThread, "3.3"); err != nil || ok {
		t.Errorf("a second keep took over: %v %v", ok, err)
	}
	if got, _ := s.ThreadStatus(ctx, slackThread); got != "2.2" {
		t.Errorf("status %q, want the first timestamp", got)
	}
}

func TestAReleasedClaimCanBeTakenAgainButAKeptStatusCannot(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	openedThread(t, s, "1")
	if ok, _ := s.ClaimStatus(ctx, slackThread); !ok {
		t.Fatal("no claim")
	}
	if err := s.ReleaseStatus(ctx, slackThread); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClaimStatus(ctx, slackThread); err != nil || !ok {
		t.Fatalf("a claim after the release: %v %v, want it taken", ok, err)
	}
	if ok, _ := s.KeepStatus(ctx, slackThread, "2.2"); !ok {
		t.Fatal("no keep")
	}
	if err := s.ReleaseStatus(ctx, slackThread); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ThreadStatus(ctx, slackThread); got != "2.2" {
		t.Errorf("status %q after a release of a kept one, want it left", got)
	}
}

func TestAThreadWithNoStatusOrNoTaskReadsAsNone(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	if got, err := s.ThreadStatus(ctx, slackThread); err != nil || got != "" {
		t.Errorf("a thread that does not exist: %q %v", got, err)
	}
	if _, _, found, err := s.ThreadOfTask(ctx, "9"); err != nil || found {
		t.Errorf("a task with no thread: %v %v", found, err)
	}
}
