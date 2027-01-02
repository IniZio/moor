package tasktest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// Memory is a Store that enforces what a database would: the version check, the unique task id and
// event key, contiguous event seqs and unique digests.
type Memory struct {
	mu       sync.Mutex
	tasks    map[domain.TaskID]domain.Task
	events   map[domain.TaskID][]domain.EventRow
	versions map[domain.TaskID][]domain.ResultVersion
	pages    map[domain.TaskID][][]byte
	specs    []domain.TaskSpecWrite
	copies   map[copyID]domain.CopySaved
	kept     map[domain.TaskID][]domain.KeptProposal
	nextKept int64
	named    map[domain.TaskID][]domain.NamedTask
	boxes    []domain.Box
	commands map[domain.TaskID][]domain.BoxCommand
	nextBox  int64
}

func NewMemory() *Memory {
	return &Memory{
		tasks:    make(map[domain.TaskID]domain.Task),
		events:   make(map[domain.TaskID][]domain.EventRow),
		versions: make(map[domain.TaskID][]domain.ResultVersion),
		pages:    make(map[domain.TaskID][][]byte),
	}
}

func (m *Memory) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return domain.Task{}, fmt.Errorf("task %s: %w", id, domain.ErrNotFound)
	}
	return clone(t), nil
}

func (m *Memory) ByKey(_ context.Context, key domain.TaskKey) (domain.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if k, ok := t.Key(); ok && k == key {
			return clone(t), nil
		}
	}
	return domain.Task{}, fmt.Errorf("key %v: %w", key, domain.ErrNotFound)
}

func (m *Memory) LiveInGroup(_ context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var live []domain.Task
	for _, t := range m.tasks {
		if k, ok := t.Key(); ok && k.Repo == repo && k.Spec == spec && k.Source == source && k.Group == group && t.State.Live() {
			live = append(live, clone(t))
		}
	}
	slices.SortFunc(live, func(a, b domain.Task) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return live, nil
}

func (m *Memory) DeliveringTasks(context.Context) ([]domain.TaskID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var owing []domain.Task
	for _, t := range m.tasks {
		if t.State == domain.Delivering {
			owing = append(owing, t)
		}
	}
	slices.SortFunc(owing, func(a, b domain.Task) int { return a.CreatedAt.Compare(b.CreatedAt) })
	ids := make([]domain.TaskID, len(owing))
	for i, t := range owing {
		ids[i] = t.ID
	}
	return ids, nil
}

// HasNewer breaks a tie in creation time by the id, as the database does.
func (m *Memory) HasNewer(_ context.Context, t domain.Task) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.tasks {
		if o.State != domain.Queued && o.Work() == t.Work() && (o.CreatedAt.After(t.CreatedAt) || o.CreatedAt.Equal(t.CreatedAt) && idAfter(o.ID, t.ID)) {
			return true, nil
		}
	}
	return false, nil
}

// RunAhead is the oldest live task of the saved task and repository of t made before it, in the order of HasNewer.
func (m *Memory) RunAhead(_ context.Context, t domain.Task) (domain.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *domain.Task
	for _, o := range m.tasks {
		if t.Spec == nil || o.Spec == nil || o.Spec.Name != t.Spec.Name || o.Repo != t.Repo || !o.State.Live() || o.ID == t.ID || !o.MadeBefore(t) {
			continue
		}
		if best == nil || o.MadeBefore(*best) {
			best = &o
		}
	}
	if best == nil {
		return domain.Task{}, false, nil
	}
	return clone(*best), true, nil
}

func idAfter(a, b domain.TaskID) bool {
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a > b
}

func (m *Memory) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.versions[id]), nil
}

// HasRow tells whether the task has a row of the kind whose data holds every field of match.
func (m *Memory) HasRow(_ context.Context, id domain.TaskID, kind domain.EventKind, match json.RawMessage) (bool, error) {
	var want map[string]any
	if err := json.Unmarshal(match, &want); err != nil {
		return false, fmt.Errorf("match %s: %w", match, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.events[id], func(r domain.EventRow) bool {
		var have map[string]any
		if r.Kind != kind || json.Unmarshal(r.Data, &have) != nil {
			return false
		}
		for k, v := range want {
			if have[k] != v {
				return false
			}
		}
		return true
	}), nil
}

// HasNote tells whether the task has a note row with exactly this text.
func (m *Memory) HasNote(_ context.Context, id domain.TaskID, text string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want, _ := json.Marshal(domain.NoteData{Text: text})
	return slices.ContainsFunc(m.events[id], func(r domain.EventRow) bool {
		return r.Kind == domain.KindNote && bytes.Equal(r.Data, want)
	}), nil
}

// HasRunNote tells whether the task's newest run, the rows after its newest reopen note, has a note row with exactly this text.
func (m *Memory) HasRunNote(_ context.Context, id domain.TaskID, text string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for _, r := range m.events[id] {
		var n domain.NoteData
		if r.Kind != domain.KindNote || json.Unmarshal(r.Data, &n) != nil {
			continue
		}
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseReopened {
			found = false
			continue
		}
		found = found || n.Text == text
	}
	return found, nil
}

// NewestNote is the task's newest note of the phase, and false when it has none.
func (m *Memory) NewestNote(_ context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.events[id]
	for i := len(rows) - 1; i >= 0; i-- {
		var n domain.NoteData
		if rows[i].Kind != domain.KindNote || json.Unmarshal(rows[i].Data, &n) != nil {
			continue
		}
		if p, _ := domain.NotePhase(n.Text); p == phase {
			return rows[i], true, nil
		}
	}
	return domain.EventRow{}, false, nil
}

// EventsAfter lists up to limit event rows of the task whose seq is above after, in seq order.
func (m *Memory) EventsAfter(_ context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.EventRow
	for _, r := range m.events[id] {
		if r.Seq > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

// NewestState is the task's newest state row, and false when it has none.
func (m *Memory) NewestState(_ context.Context, id domain.TaskID) (domain.EventRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.events[id]
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Kind == domain.KindState {
			return rows[i], true, nil
		}
	}
	return domain.EventRow{}, false, nil
}

// Page is the page stored with a version, for tests to inspect.
func (m *Memory) Page(_ context.Context, id domain.TaskID, n int) (domain.ResultPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n >= 1 && n <= len(m.versions[id]) && m.versions[id][n-1].WithdrawnBy != 0 {
		v := m.versions[id][n-1]
		return domain.ResultPage{}, &domain.WithdrawnError{Version: n, By: v.WithdrawnBy, Reason: v.WithdrawReason}
	}
	switch {
	case n < 1 || n > len(m.pages[id]):
	case m.versions[id][n-1].Manifest != nil:
		return domain.ResultPage{Manifest: m.versions[id][n-1].Manifest}, nil
	case len(m.pages[id][n-1]) != 0:
		return domain.ResultPage{Inline: bytes.Clone(m.pages[id][n-1])}, nil
	}
	return domain.ResultPage{}, fmt.Errorf("task %s page %d: %w", id, n, domain.ErrNotFound)
}

// withdraw marks the versions ws names as withdrawn by the version by, and deletes their pages, as the database does.
func (m *Memory) withdraw(id domain.TaskID, by domain.ResultVersion, ws []domain.Withdrawal) {
	vs := m.versions[id]
	for _, w := range ws {
		if w.Version < 1 || w.Version >= by.N || vs[w.Version-1].WithdrawnBy != 0 {
			continue
		}
		vs[w.Version-1].WithdrawnAt, vs[w.Version-1].WithdrawnBy, vs[w.Version-1].WithdrawReason = by.PublishedAt, by.N, w.Reason
		m.pages[id][w.Version-1] = nil
	}
}

func (m *Memory) Save(_ context.Context, w domain.TaskWrite) (domain.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(w); err != nil {
		return domain.Task{}, err
	}
	t := clone(w.Task)
	t.Version = w.Task.Version + 1
	if !w.Create {
		t.InBox = m.tasks[t.ID].InBox
	}
	m.tasks[t.ID] = t
	m.events[t.ID] = append(m.events[t.ID], w.Events...)
	if w.Spec != nil {
		m.specs = append(m.specs, *w.Spec)
	}
	if w.Result != nil {
		// A row always belongs to the task being saved, as in the database.
		v := *w.Result
		v.Task = t.ID
		m.versions[t.ID] = append(m.versions[t.ID], v)
		m.pages[t.ID] = append(m.pages[t.ID], bytes.Clone(w.Page))
		for _, inc := range w.Included {
			inc.Task = t.ID
			m.versions[t.ID] = append(m.versions[t.ID], inc)
			m.pages[t.ID] = append(m.pages[t.ID], nil)
		}
		m.withdraw(t.ID, v, w.Withdraw)
	}
	return clone(t), nil
}

// SaveTaskSpec stores w as version Base+1 of its file, refusing any other base with domain.ErrStaleSettings.
func (m *Memory) SaveTaskSpec(_ context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.specVersions(w.File); n != w.Base {
		return domain.SettingsVersion{}, fmt.Errorf("task spec %s base %d, newest %d: %w", w.File, w.Base, n, domain.ErrStaleSettings)
	}
	m.specs = append(m.specs, w)
	return domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}, nil
}

// LatestTaskSpec is the newest version of the task spec in file, or domain.ErrNotFound.
func (m *Memory) LatestTaskSpec(_ context.Context, file string) (domain.SettingsVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.specVersions(file)
	for _, w := range slices.Backward(m.specs) {
		if w.File == file {
			return domain.SettingsVersion{N: n, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}, nil
		}
	}
	return domain.SettingsVersion{}, fmt.Errorf("task spec %s: %w", file, domain.ErrNotFound)
}

func (m *Memory) DeleteBoxSpec(_ context.Context, key domain.TaskID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.specs = slices.DeleteFunc(m.specs, func(w domain.TaskSpecWrite) bool { return w.File == domain.BoxSpecFile(key) })
	return nil
}

func (m *Memory) specVersions(file string) int {
	n := 0
	for _, w := range m.specs {
		if w.File == file {
			n++
		}
	}
	return n
}

// Specs returns every task spec a task write stored, in order.
func (m *Memory) Specs() []domain.TaskSpecWrite {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.specs)
}

// Events returns every row of a task, for tests to inspect.
func (m *Memory) Events(id domain.TaskID) []domain.EventRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events[id])
}

// Tasks returns every stored task.
func (m *Memory) Tasks() []domain.Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := make([]domain.Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		all = append(all, clone(t))
	}
	slices.SortFunc(all, func(a, b domain.Task) int { return compareID(a.ID, b.ID) })
	return all
}

func compareID(a, b domain.TaskID) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (m *Memory) check(w domain.TaskWrite) error {
	if w.Task.LacksArmRun() {
		return fmt.Errorf("task %s: group %s has a Try's ending and no arm run", w.Task.ID, w.Task.Event.Group)
	}
	cur, exists := m.tasks[w.Task.ID]
	if err := m.checkRow(w, cur, exists); err != nil {
		return err
	}
	if err := checkEvents(w, cur.LastSeq); err != nil {
		return err
	}
	if w.Spec != nil && slices.ContainsFunc(m.specs, func(s domain.TaskSpecWrite) bool { return s.File == w.Spec.File }) {
		return fmt.Errorf("task spec %s: %w", w.Spec.File, domain.ErrStaleSettings)
	}
	if w.Result == nil {
		return nil
	}
	have := slices.Clone(m.versions[w.Task.ID])
	for _, v := range append([]domain.ResultVersion{*w.Result}, w.Included...) {
		if v.N != len(have)+1 || slices.ContainsFunc(have, func(h domain.ResultVersion) bool { return h.Digest == v.Digest }) {
			return fmt.Errorf("task %s result %d: %w", w.Task.ID, v.N, domain.ErrExists)
		}
		have = append(have, v)
	}
	return nil
}

func (m *Memory) checkRow(w domain.TaskWrite, cur domain.Task, exists bool) error {
	switch {
	case w.Create && exists:
		return fmt.Errorf("task %s: %w", w.Task.ID, domain.ErrExists)
	case w.Create:
		return m.checkKey(w.Task)
	case !exists:
		return fmt.Errorf("task %s: %w", w.Task.ID, domain.ErrNotFound)
	case cur.Version != w.Task.Version:
		return fmt.Errorf("task %s at version %d, write has %d: %w", w.Task.ID, cur.Version, w.Task.Version, domain.ErrStaleVersion)
	}
	return nil
}

func (m *Memory) checkKey(t domain.Task) error {
	key, ok := t.Key()
	if !ok {
		return nil
	}
	for _, other := range m.tasks {
		if k, ok := other.Key(); ok && k == key {
			return fmt.Errorf("key %v: %w", key, domain.ErrExists)
		}
	}
	return nil
}

func checkEvents(w domain.TaskWrite, lastSeq int64) error {
	seq := lastSeq
	for _, ev := range w.Events {
		seq++
		if ev.Seq != seq || ev.Task != w.Task.ID {
			return fmt.Errorf("task %s event seq %d, want %d", w.Task.ID, ev.Seq, seq)
		}
	}
	if w.Task.LastSeq != seq {
		return fmt.Errorf("task %s last_seq %d, events end at %d", w.Task.ID, w.Task.LastSeq, seq)
	}
	return nil
}

func clone(t domain.Task) domain.Task {
	t.Commands = slices.Clone(t.Commands)
	if t.Spec != nil {
		sp := *t.Spec
		t.Spec = &sp
	}
	if t.Event != nil {
		ev := *t.Event
		ev.Context = bytes.Clone(ev.Context)
		t.Event = &ev
	}
	return t
}
