package machine

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// trail is the order the sweep's deletes happen in, rows and bytes together.
type trail struct {
	mu     sync.Mutex
	events []string
}

func (t *trail) add(e string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, e)
}

func (t *trail) all() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.events...)
}

type agedObj struct {
	size     int64
	modified time.Time
}

// agedBlobs is a bucket that keeps when each blob was written and lists it the way S3 does.
type agedBlobs struct {
	mu         sync.Mutex
	objs       map[string]agedObj
	trail      *trail
	listFail   map[int]error
	deleteFail map[string]error
	lists      int
	prefixes   []string
	// onDelete runs before a delete, with the key.
	onDelete func(key string)
	// onList runs at the start of a list, with the prefix and the count of the call.
	onList func(prefix string, call int)
}

func newAgedBlobs(tr *trail) *agedBlobs { return &agedBlobs{objs: map[string]agedObj{}, trail: tr} }

func (b *agedBlobs) put(key string, size int64, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objs[key] = agedObj{size, at}
}

func (b *agedBlobs) has(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.objs[key]
	return ok
}

func (b *agedBlobs) keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.objs))
	for k := range b.objs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (b *agedBlobs) List(_ context.Context, prefix, after string, limit int) (domain.BlobPage, error) {
	if b.onList != nil {
		b.mu.Lock()
		call := b.lists + 1
		b.mu.Unlock()
		b.onList(prefix, call)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lists++
	b.prefixes = append(b.prefixes, prefix)
	if err := b.listFail[b.lists]; err != nil {
		return domain.BlobPage{}, err
	}
	var keys []string
	for k := range b.objs {
		if strings.HasPrefix(k, prefix) && k > after {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	limit = min(limit, domain.MaxBlobPage)
	page := domain.BlobPage{More: len(keys) > limit}
	for _, k := range keys[:min(limit, len(keys))] {
		page.Entries = append(page.Entries, domain.BlobEntry{Key: k, Size: b.objs[k].size, Modified: b.objs[k].modified})
	}
	return page, nil
}

func (b *agedBlobs) Delete(_ context.Context, key string) error {
	if b.onDelete != nil {
		b.onDelete(key)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.deleteFail[key]; err != nil {
		return err
	}
	delete(b.objs, key)
	b.trail.add("blob " + key)
	return nil
}

func (b *agedBlobs) Get(context.Context, string, domain.BlobRange) (io.ReadCloser, error) {
	return nil, domain.ErrBlobAbsent
}

func (b *agedBlobs) Head(context.Context, string) (domain.BlobInfo, error) {
	return domain.BlobInfo{}, domain.ErrBlobAbsent
}

func (b *agedBlobs) PresignGet(context.Context, string, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, errors.New("the sweep downloads nothing")
}

func (b *agedBlobs) PresignPut(context.Context, string, int64, domain.BlobSum, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, errors.New("the sweep uploads nothing")
}

// List on the save's test bucket: it records no times, so its blobs are never old enough to sweep.
func (b *memBlobs) List(_ context.Context, prefix, _ string, _ int) (domain.BlobPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var page domain.BlobPage
	for k, body := range b.m {
		if strings.HasPrefix(k, prefix) {
			page.Entries = append(page.Entries, domain.BlobEntry{Key: k, Size: int64(len(body))})
		}
	}
	return page, nil
}

// sweepRows is the table of saved sessions the sweep reads and removes rows from.
type sweepRows struct {
	mu         sync.Mutex
	m          map[domain.TaskID]domain.SavedSession
	trail      *trail
	deleteFail map[domain.TaskID]error
	readFail   map[domain.TaskID]error
	wonBy      map[domain.TaskID]int
}

func newSweepRows(tr *trail) *sweepRows {
	return &sweepRows{m: map[domain.TaskID]domain.SavedSession{}, trail: tr, wonBy: map[domain.TaskID]int{}}
}

func (r *sweepRows) save(s domain.SavedSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[s.Task] = s
}

func (r *sweepRows) has(id domain.TaskID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.m[id]
	return ok
}

func (r *sweepRows) SavedSession(_ context.Context, id domain.TaskID) (domain.SavedSession, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.readFail[id]; err != nil {
		return domain.SavedSession{}, false, err
	}
	s, ok := r.m[id]
	return s, ok, nil
}

func (r *sweepRows) ExpiredSessions(_ context.Context, before time.Time, limit int) ([]domain.TaskID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []domain.TaskID
	for id, s := range r.m {
		if s.SavedAt.Before(before) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids[:min(limit, len(ids))], nil
}

func (r *sweepRows) DeleteExpiredSession(_ context.Context, id domain.TaskID, before time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.deleteFail[id]; err != nil {
		return false, err
	}
	s, ok := r.m[id]
	if !ok || !s.SavedAt.Before(before) {
		return false, nil
	}
	delete(r.m, id)
	r.wonBy[id]++
	r.trail.add("row " + string(id))
	return true, nil
}

// fixedClock is a clock the test sets.
type fixedClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fixedClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}
