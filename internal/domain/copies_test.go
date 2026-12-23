package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var (
	armShop = domain.Repo{Host: domain.DefaultRepoHost, Path: "acme/shop"}
	armHome = domain.Repo{Host: domain.DefaultRepoHost, Path: "acme/home"}
	armDocs = domain.Repo{Host: domain.DefaultRepoHost, Path: "acme/docs"}
)

func armTask(repos ...domain.TaskRepo) domain.Task {
	return domain.Task{ID: "7", ArmRun: "7", Repo: armShop, Ref: "refs/pull/129/head", Commit: "4f0c2d1", Repos: repos}
}

func TestATaskATryMeasuresHoldsItsOwnRepositoryFirstThenEachOtherOneItsRowNames(t *testing.T) {
	task := armTask(
		domain.TaskRepo{Repo: armShop, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}},
		domain.TaskRepo{Repo: armHome, Actions: []domain.ForgeAction{domain.ForgeRead}, Commit: "9a1b7e3"},
		domain.TaskRepo{Repo: armDocs},
	)
	want := []domain.Copy{
		{Repo: armShop, Ref: "refs/pull/129/head", Commit: "4f0c2d1", PullRequests: domain.AccessWrite},
		{Repo: armHome, Commit: "9a1b7e3", PullRequests: domain.AccessRead},
		{Repo: armDocs},
	}
	if got := task.Copies(); !reflect.DeepEqual(got, want) {
		t.Errorf("copies %+v, want %+v", got, want)
	}
}

func TestACopyIsListedForTheTaskOwnRepositoryEvenWhenItsRowLacksIt(t *testing.T) {
	task := armTask(domain.TaskRepo{Repo: armHome, Actions: []domain.ForgeAction{domain.ForgePush}})
	want := []domain.Copy{
		{Repo: armShop, Ref: "refs/pull/129/head", Commit: "4f0c2d1"},
		{Repo: armHome, PullRequests: domain.AccessRead},
	}
	if got := task.Copies(); !reflect.DeepEqual(got, want) {
		t.Errorf("copies %+v, want %+v", got, want)
	}
}

func TestAnEntryNamesItsCopyOnceInAnyCase(t *testing.T) {
	task := armTask(
		domain.TaskRepo{Repo: domain.Repo{Host: "GitHub.com", Path: "Acme/Shop"}},
		domain.TaskRepo{Repo: armHome},
		domain.TaskRepo{Repo: domain.Repo{Host: domain.DefaultRepoHost, Path: "ACME/home"}},
	)
	got := task.Copies()
	if len(got) != 2 || got[0].Repo != armShop || got[1].Repo != armHome {
		t.Errorf("copies %+v, want the own repository and home once each", got)
	}
}

func TestOnlyARepositoryOnGitHubHasACopy(t *testing.T) {
	other := domain.Repo{Host: "gitlab.com", Path: "acme/tools"}
	task := armTask(domain.TaskRepo{Repo: other, Actions: []domain.ForgeAction{domain.ForgeRead}}, domain.TaskRepo{Repo: armHome})
	got := task.Copies()
	if len(got) != 2 || got[0].Repo != armShop || got[1].Repo != armHome {
		t.Errorf("copies %+v, want shop and home, not %s", got, other)
	}
	task.Repo = domain.Repo{Host: "gitlab.com", Path: "acme/shop"}
	if got := task.Copies(); len(got) != 1 || got[0].Repo != armHome {
		t.Errorf("a task on another host: copies %+v, want home alone", got)
	}
}

func TestACopyCarriesThePullRequestAccessTheGrantGives(t *testing.T) {
	for name, c := range map[string]struct {
		actions []domain.ForgeAction
		want    domain.AreaAccess
	}{
		"a pull request": {[]domain.ForgeAction{domain.ForgePullRequest}, domain.AccessWrite},
		"a comment":      {[]domain.ForgeAction{domain.ForgeComment}, domain.AccessWrite},
		"read":           {[]domain.ForgeAction{domain.ForgeRead}, domain.AccessRead},
		"push":           {[]domain.ForgeAction{domain.ForgePush}, domain.AccessRead},
		"no action":      {nil, ""},
	} {
		task := armTask(domain.TaskRepo{Repo: armShop, Actions: c.actions}, domain.TaskRepo{Repo: armHome, Actions: c.actions})
		got := task.Copies()
		if len(got) != 2 || got[0].PullRequests != c.want || got[1].PullRequests != c.want {
			t.Errorf("%s: copies %+v, want access %q on both", name, got, c.want)
		}
	}
}

func TestATaskNoTryMeasuresHasNoCopies(t *testing.T) {
	task := armTask(domain.TaskRepo{Repo: armShop, Actions: []domain.ForgeAction{domain.ForgePush}}, domain.TaskRepo{Repo: armHome})
	task.ArmRun = ""
	if got := task.Copies(); got != nil {
		t.Errorf("copies %+v, want none", got)
	}
}

func TestTheReaderOfACopyReadyNoteReadsBackWhatTheWriterWrote(t *testing.T) {
	for _, path := range []domain.RepoPath{"acme/shop", "acme/my-shop.js", "a.b/c-d.e"} {
		repo := domain.Repo{Host: domain.DefaultRepoHost, Path: path}
		text := domain.CopyOpened{Took: 41 * time.Second, Bytes: 212_000_000}.Note(repo)
		got, ok := domain.ReadCopyNote(text)
		if !ok || got.Repo != string(path) || got.Text != text {
			t.Errorf("ReadCopyNote(%q) = %+v, %v, want the repository %q and the text itself", text, got, ok, path)
		}
	}
	other := domain.Repo{Host: "gitlab.com", Path: "acme/tools"}
	text := domain.CopyOpened{Took: time.Second}.Note(other)
	if got, ok := domain.ReadCopyNote(text); !ok || got.Repo != other.String() {
		t.Errorf("ReadCopyNote(%q) = %+v, %v, want the repository %q", text, got, ok, other.String())
	}
}

func TestTheReaderOfACopyReadyNoteReadsBackTheTimeTheWriterWrote(t *testing.T) {
	for _, c := range []struct{ took, want time.Duration }{
		{400 * time.Millisecond, 400 * time.Millisecond},
		{2500 * time.Millisecond, 2500 * time.Millisecond},
		{9960 * time.Millisecond, 10 * time.Second},
		{41 * time.Second, 41 * time.Second},
		{60 * time.Second, time.Minute},
		{185 * time.Second, 3*time.Minute + 5*time.Second},
		{3600 * time.Second, time.Hour},
		{3660 * time.Second, time.Hour + time.Minute},
	} {
		text := domain.CopyOpened{Took: c.took, Bytes: 212_000_000}.Note(armShop)
		got, ok := domain.ReadCopyNote(text)
		if !ok || !got.Timed || got.Took != c.want {
			t.Errorf("ReadCopyNote(%q) = %+v, %v, want the time %v", text, got, ok, c.want)
		}
	}
}

func TestTheReaderOfACopyReadyNoteKeepsTheNoteWhoseTimeItCannotRead(t *testing.T) {
	for _, text := range []string{
		"copy of acme/shop ready in soon, 212 MB",
		"copy of acme/shop ready in , 212 MB",
		"copy of acme/shop ready in 41, 212 MB",
		"copy of acme/shop ready in 5 s 3 min, 212 MB",
		"copy of acme/shop ready in -3 s, 212 MB",
		"copy of acme/shop ready in 2 days, 212 MB",
	} {
		got, ok := domain.ReadCopyNote(text)
		if !ok || got.Timed || got.Took != 0 || got.Repo != "acme/shop" || got.Text != text {
			t.Errorf("ReadCopyNote(%q) = %+v, %v, want the note kept with no time", text, got, ok)
		}
	}
}

func TestTheReaderOfACopyReadyNoteSaysNoToAnyOtherText(t *testing.T) {
	for _, text := range []string{
		"",
		"pulling the image",
		"checkout: main at 5f0e2b1",
		"setup: copy of acme/shop ready in 41 s, 212 MB",
		"see the copy of acme/shop ready in 41 s, 212 MB",
		"copy of acme/shop broke",
		"copy of acme/shop ready in 41 s, 212 MB: more",
		"Copy of acme/shop ready in 41 s, 212 MB",
	} {
		if got, ok := domain.ReadCopyNote(text); ok {
			t.Errorf("ReadCopyNote(%q) = %+v, want no", text, got)
		}
	}
}
