package blobs_test

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
)

func listed(t *testing.T, s *blobs.Store, prefix, after string, limit int) domain.BlobPage {
	t.Helper()
	page, err := s.List(context.Background(), prefix, after, limit)
	if err != nil {
		t.Fatalf("list %q after %q: %v", prefix, after, err)
	}
	return page
}

func keysOf(page domain.BlobPage) []string {
	keys := make([]string, len(page.Entries))
	for i, e := range page.Entries {
		keys[i] = e.Key
	}
	return keys
}

func TestListNamesTheKeysUnderAPrefixWithSizeAndTime(t *testing.T) {
	s := open(t, nil)
	before := time.Now().Add(-time.Minute)
	put(t, s, "sessions/1/a", []byte("aaaa"))
	put(t, s, "sessions/1/b", []byte("bb"))
	put(t, s, "sessions/10/a", []byte("c"))
	put(t, s, "results/1/page.html", []byte("never listed"))
	page := listed(t, s, "sessions/", "", 100)
	if got := keysOf(page); len(got) != 3 || got[0] != "sessions/1/a" || got[1] != "sessions/1/b" || got[2] != "sessions/10/a" || page.More {
		t.Fatalf("sessions/ lists %v more=%v, want its three keys in order and no more", got, page.More)
	}
	if e := page.Entries[0]; e.Size != 4 || e.Modified.Before(before) || e.Modified.After(time.Now().Add(time.Minute)) {
		t.Errorf("entry %+v: want size 4 and a time of now", e)
	}
	if got := keysOf(listed(t, s, "sessions/1/", "", 100)); len(got) != 2 {
		t.Errorf("sessions/1/ lists %v, want two keys, none of task 10", got)
	}
}

func TestListPagesByAfterAndSaysWhenMoreFollow(t *testing.T) {
	s := open(t, nil)
	for _, k := range []string{"p/1", "p/2", "p/3", "p/4", "p/5"} {
		put(t, s, k, []byte(k))
	}
	first := listed(t, s, "p/", "", 2)
	if got := keysOf(first); len(got) != 2 || got[0] != "p/1" || got[1] != "p/2" || !first.More {
		t.Fatalf("first page %v more=%v", got, first.More)
	}
	second := listed(t, s, "p/", "p/2", 2)
	if got := keysOf(second); len(got) != 2 || got[0] != "p/3" || got[1] != "p/4" || !second.More {
		t.Fatalf("second page %v more=%v", got, second.More)
	}
	last := listed(t, s, "p/", "p/4", 2)
	if got := keysOf(last); len(got) != 1 || got[0] != "p/5" || last.More {
		t.Fatalf("last page %v more=%v, want p/5 and no more", got, last.More)
	}
	if none := listed(t, s, "p/", "p/5", 2); len(none.Entries) != 0 || none.More {
		t.Errorf("after the last key: %+v", none)
	}
}

func TestListLeavesOutTheStoresPrefixAndNeverReachesBesideIt(t *testing.T) {
	cfg := blobstest.Start(t)
	plain, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Prefix = "nightly"
	prefixed, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	put(t, prefixed, "sessions/1/a", []byte("x"))
	put(t, plain, "sessions/1/outside", []byte("another deployment's"))
	if got := keysOf(listed(t, prefixed, "sessions/", "", 10)); len(got) != 1 || got[0] != "sessions/1/a" {
		t.Errorf("the prefixed store lists %v, want sessions/1/a alone", got)
	}
	if got := keysOf(listed(t, prefixed, "sessions/", "sessions/1/a", 10)); len(got) != 0 {
		t.Errorf("after its last key the prefixed store lists %v", got)
	}
}

func TestListTakesAtMostOnePageAndNeverZeroKeys(t *testing.T) {
	s := open(t, nil)
	put(t, s, "q/1", []byte("1"))
	put(t, s, "q/2", []byte("2"))
	if got := keysOf(listed(t, s, "q/", "", 0)); len(got) != 0 {
		// A limit of nothing asks nothing: the caller gets no key and no error.
		t.Errorf("limit 0 lists %v", got)
	}
	if got := keysOf(listed(t, s, "q/", "", domain.MaxBlobPage*5)); len(got) != 2 {
		t.Errorf("a limit past the page lists %v, want both keys", got)
	}
}

func TestDeleteTakesAKeyOutOfAListingAndAnAbsentOneIsNotAnError(t *testing.T) {
	s := open(t, nil)
	put(t, s, "d/1", []byte("1"))
	if err := s.Delete(context.Background(), "d/1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(context.Background(), "d/1"); err != nil {
		t.Errorf("delete of an absent key: %v", err)
	}
	if got := keysOf(listed(t, s, "d/", "", 10)); len(got) != 0 {
		t.Errorf("a deleted key is listed: %v", got)
	}
}

func TestAStampedStoreListsBlobsAsOldAsTheTestSaysAndStillChecksSignatures(t *testing.T) {
	then := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	s, err := blobs.New(blobstest.StartStamped(t, func() time.Time { return then }))
	if err != nil {
		t.Fatal(err)
	}
	put(t, s, "old/a", []byte("a"))
	page := listed(t, s, "old/", "", 10)
	if len(page.Entries) != 1 || !page.Entries[0].Modified.Equal(then) {
		t.Fatalf("listed %+v, want one blob stamped %v", page.Entries, then)
	}
}
