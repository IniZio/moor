package storetest

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// resultPages: a page is stored with its version in one write, read back by version, and gone with a refused write.
func resultPages(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	for n, page := range []string{"<h1>one</h1>", "<h1>two</h1>"} {
		r := domain.ResultVersion{N: n + 1, EntryURL: "u", Line: "l", Digest: page, PublishedAt: at(int64(n))}
		saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &r, Page: []byte(page)})
		if err != nil {
			t.Fatal(err)
		}
		cur = saved
	}
	readPages(t, s)
	dup := domain.ResultVersion{N: 3, Digest: "<h1>one</h1>"}
	_, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &dup, Page: []byte("<h1>three</h1>")})
	wantErr(t, "the same digest", err, domain.ErrExists)
	if _, err := s.Page(ctx, "t1", 3); err == nil {
		t.Error("a refused write left its page")
	}
}

// resultOutputs: a version keeps the output it is of, and one that names none is of the default.
func resultOutputs(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	for n, name := range []string{"report", "cases"} {
		r := domain.ResultVersion{N: n + 1, Output: name, Digest: name}
		saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &r})
		if err != nil {
			t.Fatal(err)
		}
		cur = saved
	}
	v, err := s.Store.Versions(ctx, "t1")
	if err != nil || len(v) != 2 || v[0].Output != "report" || v[1].Output != "cases" {
		t.Errorf("versions = %+v, %v", v, err)
	}
}

// includedVersions: the versions of the tables a page includes are stored in the write of the page's version, numbered
// after it, and a refused one undoes the whole write.
func includedVersions(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	page := domain.ResultVersion{N: 1, Output: "report", Digest: "report"}
	cases := domain.ResultVersion{N: 2, Output: "cases", Line: "2 cases · 2 Pass", Summary: "| case |", Digest: "included cases"}
	saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &page, Page: []byte("<p>r</p>"), Included: []domain.ResultVersion{cases}})
	if err != nil {
		t.Fatal(err)
	}
	again := domain.ResultVersion{N: 3, Output: "report", Digest: "report again"}
	dup := domain.ResultVersion{N: 4, Output: "cases", Digest: "included cases"}
	_, err = s.Store.Save(ctx, domain.TaskWrite{Task: saved, Result: &again, Included: []domain.ResultVersion{dup}})
	wantErr(t, "an included version of a digest the task holds", err, domain.ErrExists)
	v, err := s.Store.Versions(ctx, "t1")
	if err != nil || len(v) != 2 || v[0].Output != "report" || v[1].Output != "cases" || v[1].N != 2 || v[1].Line != cases.Line || v[1].Summary != cases.Summary {
		t.Errorf("versions = %+v, %v", v, err)
	}
}

// resultWithoutAPage: a version published with no page has none to read.
func resultWithoutAPage(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &domain.ResultVersion{N: 1, Digest: "d"}}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Page(ctx, "t1", 1)
	wantErr(t, "a version with no page", err, domain.ErrNotFound)
}

// withdrawnVersions: a version that withdraws an earlier one marks its row and deletes its page in the same write, and
// a second withdrawal of it changes nothing.
func withdrawnVersions(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	for n, w := range [][]domain.Withdrawal{nil, {{Version: 1, Reason: "it showed a token"}}, {{Version: 1, Reason: "again"}}} {
		r := domain.ResultVersion{N: n + 1, EntryURL: "u", Line: "l", Digest: strconv.Itoa(n), PublishedAt: at(int64(n + 1))}
		saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &r, Page: []byte("page " + strconv.Itoa(n+1)), Withdraw: w})
		if err != nil {
			t.Fatal(err)
		}
		cur = saved
	}
	readWithdrawn(t, s)
}

func readWithdrawn(t *testing.T, s Subject) {
	ctx := context.Background()
	var gone *domain.WithdrawnError
	if _, err := s.Page(ctx, "t1", 1); !errors.As(err, &gone) || *gone != (domain.WithdrawnError{Version: 1, By: 2, Reason: "it showed a token"}) {
		t.Errorf("page 1: %v", err)
	}
	if got, err := s.Page(ctx, "t1", 2); err != nil || string(got.Inline) != "page 2" {
		t.Errorf("page 2 = %q, %v", got.Inline, err)
	}
	v, err := s.Store.Versions(ctx, "t1")
	if err != nil || len(v) != 3 {
		t.Fatalf("versions = %v, %v", v, err)
	}
	if v[0].WithdrawnBy != 2 || !v[0].WithdrawnAt.Equal(at(2)) || v[0].WithdrawReason != "it showed a token" || v[0].Line != "l" {
		t.Errorf("the withdrawn version = %+v", v[0])
	}
	if v[1].WithdrawnBy != 0 || !v[1].WithdrawnAt.IsZero() || v[1].WithdrawReason != "" {
		t.Errorf("a standing version = %+v", v[1])
	}
}

// notes: HasNote finds a note row by its exact text, in the task's own rows only.
func notes(t *testing.T, s Subject) {
	ctx := context.Background()
	task := person("t1")
	task.LastSeq = 3
	rows := eventsFrom("t1", 1, 3)
	rows[1].Data = []byte(`{"text":"desk up: m-1"}`)
	rows[2].Kind, rows[2].Data = domain.KindError, []byte(`{"text":"box up"}`)
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: rows}); err != nil {
		t.Fatal(err)
	}
	create(t, s, person("t2"))
	for text, want := range map[string]bool{"x": true, "desk up: m-1": true, "desk up": false, "box up": false, "": false} {
		if got, err := s.Store.HasNote(ctx, "t1", text); err != nil || got != want {
			t.Errorf("HasNote(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	if got, err := s.Store.HasNote(ctx, "t2", "desk up: m-1"); err != nil || got {
		t.Errorf("another task's note was found: %v, %v", got, err)
	}
}

// runNotes: HasRunNote finds a note row only after the task's newest reopen note, so a reopened run notes its steps again.
func runNotes(t *testing.T, s Subject) {
	ctx := context.Background()
	task := person("t1")
	task.LastSeq = 3
	rows := eventsFrom("t1", 1, 3)
	rows[0].Data = []byte(`{"text":"desk up: m-1"}`)
	rows[1].Data = []byte(`{"text":"reopened: mia"}`)
	rows[2].Data = []byte(`{"text":"prompt sent"}`)
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: rows}); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{"desk up: m-1": false, "prompt sent": true, "reopened: mia": false} {
		if got, err := s.Store.HasRunNote(ctx, "t1", text); err != nil || got != want {
			t.Errorf("HasRunNote(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	if got, err := s.Store.HasNote(ctx, "t1", "desk up: m-1"); err != nil || !got {
		t.Errorf("HasNote still finds the first run's note: %v, %v", got, err)
	}
}

func readPages(t *testing.T, s Subject) {
	ctx := context.Background()
	for n, want := range []string{"<h1>one</h1>", "<h1>two</h1>"} {
		got, err := s.Page(ctx, "t1", n+1)
		if err != nil || string(got.Inline) != want || got.Manifest != nil {
			t.Errorf("page %d = %q, %v", n+1, got.Inline, err)
		}
	}
	for _, n := range []int{0, 3} {
		_, err := s.Page(ctx, "t1", n)
		wantErr(t, "a version that does not exist", err, domain.ErrNotFound)
	}
	_, err := s.Page(ctx, "nope", 1)
	wantErr(t, "a task that does not exist", err, domain.ErrNotFound)
}

// resultManifests: a version published as files keeps its manifest, read back by Page and Versions, and still keeps
// it once withdrawn, so the blobs it names can be deleted again.
func resultManifests(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	m := domain.ResultManifest{Entry: "index.html", Files: []domain.ResultFile{
		{Path: "index.html", Size: 5, Sum: sha256.Sum256([]byte("<p>x")), ContentType: "text/html; charset=utf-8"},
		{Path: "shots/a b.png", Size: 3, Sum: sha256.Sum256([]byte("png")), ContentType: "image/png"},
	}}
	for n, w := range [][]domain.Withdrawal{nil, {{Version: 1, Reason: "wrong build"}}} {
		r := domain.ResultVersion{N: n + 1, EntryURL: "u", Line: "l", Digest: strconv.Itoa(n), PublishedAt: at(int64(n)), Manifest: &m}
		saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &r, Withdraw: w})
		if err != nil {
			t.Fatal(err)
		}
		cur = saved
	}
	if got, err := s.Page(ctx, "t1", 2); err != nil || got.Inline != nil || got.Manifest == nil || !reflect.DeepEqual(*got.Manifest, m) {
		t.Errorf("page 2 = %+v, %v", got, err)
	}
	var gone *domain.WithdrawnError
	if _, err := s.Page(ctx, "t1", 1); !errors.As(err, &gone) {
		t.Errorf("page 1: %v", err)
	}
	v, err := s.Store.Versions(ctx, "t1")
	if err != nil || len(v) != 2 || v[0].Manifest == nil || !reflect.DeepEqual(*v[0].Manifest, m) || v[0].WithdrawnBy != 2 {
		t.Fatalf("versions = %+v, %v", v, err)
	}
}
