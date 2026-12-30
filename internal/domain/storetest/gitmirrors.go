package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// GitMirrorStore keeps one row per machine and repository of the git mirrors the runners list. It mirrors the
// interface in package gitcache, which this package cannot import.
type GitMirrorStore interface {
	// SaveGitMirrors makes the machine's rows the ones given: a repository not given loses its row, and a row given
	// keeps the later of its stored and given UsedAt. Other machines' rows stay.
	SaveGitMirrors(ctx context.Context, machine domain.RunnerID, rows []domain.MirrorRow) error
	// GitMirrors lists the machine's rows by repository.
	GitMirrors(ctx context.Context, machine domain.RunnerID) ([]domain.MirrorRow, error)
	// AllGitMirrors lists every row by repository, then machine.
	AllGitMirrors(ctx context.Context) ([]domain.MirrorRow, error)
	// DropGitMirrors removes the machine's rows of the repositories, matched as domain.MirrorKey matches them.
	DropGitMirrors(ctx context.Context, machine domain.RunnerID, repos []domain.Repo) error
}

// RunGitMirrors runs every git mirror case on a fresh store.
func RunGitMirrors(t *testing.T, fresh func(t *testing.T) GitMirrorStore) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, GitMirrorStore)
	}{
		{"a saved row reads back whole", mirrorsReadBack},
		{"a save replaces the machine's rows and leaves other machines'", mirrorsReplace},
		{"a save keeps the later use", mirrorsKeepUse},
		{"dropping rows matches the repository in any case", mirrorsDrop},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, fresh(t))
		})
	}
}

var (
	mirrorAt   = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	mirrorShop = domain.Repo{Host: "forge.example", Path: "acme/shop"}
	mirrorDocs = domain.Repo{Host: "forge.example", Path: "acme/docs"}
)

func fullMirror(repo domain.Repo, machine domain.RunnerID) domain.MirrorRow {
	return domain.MirrorRow{
		Repo: repo, Machine: machine, Branch: "main", Tip: "8d1e04f0a1b2c3d4", SizeBytes: 84_000_000, Packs: 3,
		FilledAt: mirrorAt, RefreshedAt: mirrorAt.Add(time.Hour), UsedAt: mirrorAt.Add(2 * time.Hour), FirstFillSeconds: 802.5,
	}
}

func saveMirrors(t *testing.T, s GitMirrorStore, machine domain.RunnerID, rows ...domain.MirrorRow) {
	t.Helper()
	if err := s.SaveGitMirrors(context.Background(), machine, rows); err != nil {
		t.Fatal(err)
	}
}

func machineMirrors(t *testing.T, s GitMirrorStore, machine domain.RunnerID) []domain.MirrorRow {
	t.Helper()
	got, err := s.GitMirrors(context.Background(), machine)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func sameMirror(a, b domain.MirrorRow) bool {
	return a.Repo == b.Repo && a.Machine == b.Machine && a.Branch == b.Branch && a.Tip == b.Tip && a.SizeBytes == b.SizeBytes &&
		a.Packs == b.Packs && a.FilledAt.Equal(b.FilledAt) && a.RefreshedAt.Equal(b.RefreshedAt) && a.UsedAt.Equal(b.UsedAt) &&
		a.FirstFillSeconds == b.FirstFillSeconds && a.Failure == b.Failure
}

func mirrorsReadBack(t *testing.T, s GitMirrorStore) {
	broken := domain.MirrorRow{Repo: mirrorDocs, Machine: "m1", SizeBytes: 10, Failure: "the mirror has no complete fill"}
	saveMirrors(t, s, "m1", fullMirror(mirrorShop, "m1"), broken)
	got := machineMirrors(t, s, "m1")
	if len(got) != 2 || !sameMirror(got[0], broken) || !sameMirror(got[1], fullMirror(mirrorShop, "m1")) {
		t.Errorf("read back %+v", got)
	}
}

func mirrorsReplace(t *testing.T, s GitMirrorStore) {
	saveMirrors(t, s, "m1", fullMirror(mirrorShop, "m1"), fullMirror(mirrorDocs, "m1"))
	saveMirrors(t, s, "m2", fullMirror(mirrorShop, "m2"))
	saveMirrors(t, s, "m1", fullMirror(mirrorDocs, "m1"))
	if got := machineMirrors(t, s, "m1"); len(got) != 1 || got[0].Repo != mirrorDocs {
		t.Errorf("m1 holds %+v, want docs alone", got)
	}
	all, err := s.AllGitMirrors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Repo != mirrorDocs || all[1].Repo != mirrorShop || all[1].Machine != "m2" {
		t.Errorf("all rows are %+v, want docs on m1 and shop on m2", all)
	}
	saveMirrors(t, s, "m1")
	if got := machineMirrors(t, s, "m1"); len(got) != 0 {
		t.Errorf("an empty save left %+v", got)
	}
}

func mirrorsKeepUse(t *testing.T, s GitMirrorStore) {
	row := fullMirror(mirrorShop, "m1")
	saveMirrors(t, s, "m1", row)
	older := row
	older.UsedAt, older.SizeBytes = mirrorAt, 90_000_000
	saveMirrors(t, s, "m1", older)
	got := machineMirrors(t, s, "m1")
	if len(got) != 1 || !got[0].UsedAt.Equal(row.UsedAt) || got[0].SizeBytes != 90_000_000 {
		t.Errorf("after an older use the row is %+v, want the later use kept and the new size", got)
	}
	newer := row
	newer.UsedAt = row.UsedAt.Add(time.Hour)
	saveMirrors(t, s, "m1", newer)
	if got := machineMirrors(t, s, "m1"); len(got) != 1 || !got[0].UsedAt.Equal(newer.UsedAt) {
		t.Errorf("after a newer use the row is %+v", got)
	}
}

func mirrorsDrop(t *testing.T, s GitMirrorStore) {
	saveMirrors(t, s, "m1", fullMirror(mirrorShop, "m1"), fullMirror(mirrorDocs, "m1"))
	saveMirrors(t, s, "m2", fullMirror(mirrorShop, "m2"))
	if err := s.DropGitMirrors(context.Background(), "m1", []domain.Repo{{Host: "Forge.Example", Path: "Acme/Shop"}}); err != nil {
		t.Fatal(err)
	}
	if got := machineMirrors(t, s, "m1"); len(got) != 1 || got[0].Repo != mirrorDocs {
		t.Errorf("m1 holds %+v, want docs alone", got)
	}
	if got := machineMirrors(t, s, "m2"); len(got) != 1 {
		t.Errorf("m2 holds %+v, want its shop row kept", got)
	}
}
