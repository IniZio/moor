package web

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

var (
	mirrorNow  = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	mirrorShop = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	goodMirror = domain.MirrorRow{
		Repo: mirrorShop, Machine: "m1", Branch: "main", Tip: "8d1e04f3a9c2b7e1", SizeBytes: 84_000_000, Packs: 3,
		FilledAt: mirrorNow.Add(-72 * time.Hour), RefreshedAt: mirrorNow.Add(-2 * time.Hour), UsedAt: mirrorNow.Add(-2 * time.Hour), FirstFillSeconds: 802,
	}
	badMirror = domain.MirrorRow{Repo: mirrorShop, Machine: "m2", SizeBytes: 3_000_000, Failure: "the mirror has no complete fill: the last fill stopped before it finished"}
)

func mirrorInfo(setup string) domain.RepositoryInfo {
	ready := domain.WarmRow{
		Repo: mirrorShop, Machine: "m1", Key: "k1", Phase: domain.WarmReady, Branch: "main", Commit: "8d1e04f3a9c2b7e1",
		QueuedAt: mirrorNow.Add(-5 * time.Hour), StartedAt: mirrorNow.Add(-5 * time.Hour), BuiltAt: mirrorNow.Add(-4 * time.Hour), EndedAt: mirrorNow.Add(-4 * time.Hour),
		Output: "installed 41 packages",
	}
	return domain.RepositoryInfo{
		Repo: mirrorShop, Allowed: true, Setup: setup,
		Machines: []domain.RepositoryMachine{
			{Machine: "m1", Name: "build-1", State: domain.MachineLinked, Rows: []domain.WarmRow{ready}, Mirror: &goodMirror},
			{Machine: "m2", Name: "build-2", State: domain.MachineLinked, Mirror: &badMirror},
			{Machine: "m3", Name: "build-3", State: domain.MachineLinked},
		},
	}
}

func markup(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestEachMachinesGitMirrorShowsItsLineOnTheRepositoryPageAndTheList(t *testing.T) {
	good, bad := domain.GitCacheLine(goodMirror.Line(mirrorNow)), domain.GitCacheLine(badMirror.Line(mirrorNow))
	if !strings.HasPrefix(good, "Git cache: 84.0 MB, main at 8d1e04f") || !strings.HasPrefix(bad, "Git cache: Failed: the mirror has no complete fill") {
		t.Errorf("the lines read %q and %q", good, bad)
	}
	withSetup, plain := repoRowOf(mirrorInfo("make setup"), mirrorNow), repoRowOf(mirrorInfo(""), mirrorNow)
	for _, row := range []repoRowView{withSetup, plain} {
		if row.Machines[0].Mirror != good || row.Machines[1].Mirror != bad || row.Machines[2].Mirror != "" {
			t.Errorf("the machines' lines are %q, %q and %q", row.Machines[0].Mirror, row.Machines[1].Mirror, row.Machines[2].Mirror)
		}
	}
	hasMirrorLines(t, "repository page", markup(t, repositoryBody(withSetup)), good, bad)
	hasMirrorLines(t, "list with a setup command", markup(t, repositoryRows([]repoRowView{withSetup})), good, bad)
	plainList := markup(t, repositoryRows([]repoRowView{plain}))
	hasMirrorLines(t, "list of a plain checkout", plainList, good, bad)
	for _, name := range []string{"build-1", "build-2"} {
		if !strings.Contains(plainList, name) {
			t.Errorf("the plain checkout's mirror lines do not name %s", name)
		}
	}
}

func hasMirrorLines(t *testing.T, where, page string, lines ...string) {
	t.Helper()
	for _, want := range lines {
		if !strings.Contains(page, htmlEscape(want)) {
			t.Errorf("%s lacks %q", where, want)
		}
	}
	if n := strings.Count(page, "Git cache: ") - strings.Count(page, `title="Git cache: `); n != len(lines) {
		t.Errorf("%s shows %d git cache lines, want one per machine with a mirror", where, n)
	}
}

func TestTheRepositoryPageWithAMirrorLineCanBeSavedAsAPage(t *testing.T) {
	dir := os.Getenv("GITCACHE_PAGE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	row := repoRowOf(mirrorInfo("make setup"), mirrorNow)
	body := strings.ReplaceAll(markup(t, repositoryBody(row)), "<details ", "<details open ")
	doc := "<!doctype html><meta charset=utf-8><link rel=stylesheet href=static/style.css><body><main class=\"col\" style=\"padding:24px\">" +
		body + "<div class=\"list\">" + markup(t, repositoryRows([]repoRowView{row, repoRowOf(mirrorInfo(""), mirrorNow)})) + "</div></main>"
	if err := os.WriteFile(filepath.Join(dir, "S8-repository-mirror-line.html"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	static, err := filepath.Abs("static")
	if err != nil {
		t.Fatal(err)
	}
	plain := repoRowOf(mirrorInfo(""), mirrorNow)
	plain.ID, plain.Name, plain.Can, row.Can = "plain", "example-org/shop-api", "read only", "push"
	screens := map[string]templ.Component{
		"final-repositories.html": repositoriesScreen(repositoriesView{Rows: []repoRowView{row, plain}, Installed: 2}),
		"final-repository.html":   repositoryScreen(repositoryView{Row: row}),
	}
	for name, c := range screens {
		page := strings.ReplaceAll(markup(t, c), `"/static/`, `"file://`+static+"/")
		if err := os.WriteFile(filepath.Join(dir, name), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
