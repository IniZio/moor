package domain_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var mirrorFacts = domain.GitCacheFacts{Branch: "main", Tip: "8d1e04f9a2b3c4d5e6f708192a3b4c5d6e7f8091", FillSeconds: 0.8, FillBytes: 68_000, FirstFillSeconds: 802}

type lineCase struct {
	name   string
	use    domain.GitCacheUse
	want   string
	failed bool
}

var (
	lim      = domain.DefaultGitCacheLimits()
	checkout = domain.MirrorCheckout{Seconds: 2.1, FetchedBytes: 137_000}
	longWhy  = strings.Repeat("fatal: unable to access the forge ", 20)
)

func withFill(seconds float64, bytes int64) domain.GitCacheFacts {
	f := mirrorFacts
	f.FillSeconds, f.FillBytes = seconds, bytes
	return f
}

func withFirstFill(seconds float64) domain.GitCacheFacts {
	f := mirrorFacts
	f.FirstFillSeconds = seconds
	return f
}

func usedCases() []lineCase {
	filled := domain.GitCacheFacts{Branch: "main", Tip: "8d1e04f9", FillSeconds: 802, FillBytes: 81_700_000}
	const mirror = "Git cache: hit. Reused the mirror of main at 8d1e04f, already up to date."
	const fill = "Git cache: first fill. Made this machine's copy of the mirror of main at 8d1e04f: fetched 81.7 MB in 13 min 22 s. Later starts on this repository here reuse it."
	const took = " Checkout took 2.1 s and fetched 137 KB."
	const saved = " About 13 min saved (the first fill here took 13 min 22 s)."
	return []lineCase{
		{"hit", domain.NewGitCacheHit(mirrorFacts).Checked(checkout, lim), mirror + took + saved, false},
		{"hit without checkout facts", domain.NewGitCacheHit(mirrorFacts), mirror + saved, false},
		{"hit with an unknown first fill", domain.NewGitCacheHit(withFirstFill(0)).Checked(checkout, lim), mirror + took, false},
		{"hit on a repository that fills fast", domain.NewGitCacheHit(withFirstFill(5)).Checked(checkout, lim), mirror + took, false},
		{"hit with no branch", domain.NewGitCacheHit(domain.GitCacheFacts{}), "Git cache: hit. Reused the mirror, already up to date.", false},
		{"first fill", domain.NewGitCacheFilled(filled), fill, false},
		{"first fill then checkout", domain.NewGitCacheFilled(filled).Checked(domain.MirrorCheckout{Seconds: 1.1}, lim), fill + " Checkout took 1.1 s and fetched 0 B.", false},
		{
			"refreshed", domain.NewGitCacheRefreshed(withFill(53, 5_400_000)).Checked(checkout, lim),
			"Git cache: refreshed. Brought the mirror of main at 8d1e04f up to date: fetched 5.4 MB in 53 s." + took + " About 12 min saved (the first fill here took 13 min 22 s).", false,
		},
	}
}

func failedCases() []lineCase {
	hit := domain.NewGitCacheHit(mirrorFacts)
	const lead = "Git cache: broken. The mirror did not help this start: "
	const tail = ". It will be removed and filled again."
	const nolink = "Git cache: not used. This start fetched from the code host with no mirror. Why: "
	named := domain.MirrorCheckout{Stderr: "error: object directory /git-cache/x/y.git/objects does not exist\nok", MirrorPath: "/git-cache/x/y.git"}
	return []lineCase{
		{"not used", domain.NewGitCacheNotUsed("fatal: could not read from remote repository"), nolink + "fatal: could not read from remote repository", true},
		{"not used with a blank reason", domain.NewGitCacheNotUsed(" \n"), nolink + "no reason was reported", true},
		{"not used with a long reason", domain.NewGitCacheNotUsed(longWhy), nolink + cutWords(longWhy, 300) + "\n" + strings.Join(strings.Fields(longWhy), " "), true},
		{
			"broken by a failed checkout", hit.Checked(domain.MirrorCheckout{Failed: true, Stderr: "x\nfatal: bad object\n"}, lim),
			lead + "the checkout failed with the mirror in place: fatal: bad object" + tail, true,
		},
		{
			"broken by a line naming the mirror", hit.Checked(named, lim),
			lead + "git complained about the mirror: error: object directory /git-cache/x/y.git/objects does not exist" + tail, true,
		},
		{"broken with a long reason", domain.NewGitCacheBroken(longWhy), lead + cutWords(longWhy, 300) + " It will be removed and filled again.\n" + strings.Join(strings.Fields(longWhy), " "), true},
		{"broken with a reason that ends a sentence", domain.NewGitCacheBroken("fatal: bad pack."), lead + "fatal: bad pack" + tail, true},
		{
			"broken by too many bytes", hit.Checked(domain.MirrorCheckout{Seconds: 700, FetchedBytes: 81_600_000}, lim),
			lead + "the checkout fetched 81.6 MB from the code host although the mirror was there" + tail, true,
		},
		{
			"skipped with a mirror", domain.NewGitCacheSkipped(3_200_000_000, true).Checked(checkout, lim),
			"Git cache: skipped. Only 3.2 GB of disk was free, so the mirror was not updated. This start used it as it stands. Checkout took 2.1 s and fetched 137 KB.", false,
		},
		{
			"skipped with none", domain.NewGitCacheSkipped(900_000_000, false).Checked(checkout, lim),
			"Git cache: skipped. Only 900 MB of disk was free, so no mirror was made. This start fetched from the code host.", false,
		},
	}
}

func TestGitCacheLine(t *testing.T) {
	for _, tc := range append(usedCases(), failedCases()...) {
		if got := tc.use.Line(); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if tc.use.Failed() != tc.failed {
			t.Errorf("%s: Failed = %v", tc.name, tc.use.Failed())
		}
		phase, detail := domain.NotePhase(tc.use.Note())
		if phase != domain.PhaseGitCache || domain.GitCacheLine(detail) != tc.use.Line() || domain.GitCacheDetailFailed(detail) != tc.failed {
			t.Errorf("%s: note %q does not carry the line", tc.name, tc.use.Note())
		}
	}
}

func cutWords(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	cut := s[:n]
	cut = cut[:strings.LastIndexByte(cut, ' ')]
	return strings.TrimRight(cut, " ;,:") + "…"
}

func TestGitCacheCheckedKeepsStatesWithNoMirror(t *testing.T) {
	lim := domain.DefaultGitCacheLimits()
	big := domain.MirrorCheckout{FetchedBytes: 900_000_000}
	for _, u := range []domain.GitCacheUse{domain.NewGitCacheNotUsed("x"), domain.NewGitCacheSkipped(1, false), domain.NewGitCacheBroken("y")} {
		if got := u.Checked(big, lim); got != u {
			t.Errorf("%s changed by a checkout", u.State())
		}
	}
	if got := domain.NewGitCacheHit(mirrorFacts).Checked(big, domain.GitCacheLimits{}); got.State() != domain.GitCacheHit {
		t.Errorf("a zero bound still judged: %s", got.State())
	}
}

func TestGitCacheSizesAndTimes(t *testing.T) {
	lim := domain.GitCacheLimits{}
	line := func(fetched int64, secs float64) string {
		return domain.NewGitCacheHit(domain.GitCacheFacts{}).Checked(domain.MirrorCheckout{Seconds: secs, FetchedBytes: fetched}, lim).Detail()
	}
	for _, tc := range []struct {
		fetched int64
		secs    float64
		want    string
	}{
		{0, 0, "Checkout took 0.0 s and fetched 0 B."},
		{999, 9.96, "Checkout took 10 s and fetched 999 B."},
		{999_600, 59.6, "Checkout took 1 min and fetched 1.0 MB."},
		{99_960, 61, "Checkout took 1 min 1 s and fetched 100 KB."},
		{12_345_678, 3600, "Checkout took 1 h and fetched 12.3 MB."},
		{2_500_000_000, 5400, "Checkout took 1 h 30 min and fetched 2.5 GB."},
	} {
		if got := line(tc.fetched, tc.secs); !strings.HasSuffix(got, tc.want) {
			t.Errorf("%d bytes %.2f s: %q, want ending %q", tc.fetched, tc.secs, got, tc.want)
		}
	}
}

func TestGitCacheSavedWording(t *testing.T) {
	for _, tc := range []struct {
		first, fill float64
		want        string
	}{
		{30, 1, "About 30 s saved"},
		{47, 0, "About 45 s saved"},
		{100, 0, "About 2 min saved"},
		{4000, 0, "About 1 h 5 min saved"},
	} {
		got := domain.NewGitCacheHit(domain.GitCacheFacts{FirstFillSeconds: tc.first, FillSeconds: tc.fill}).Detail()
		if !strings.Contains(got, tc.want) {
			t.Errorf("first fill %.0f: %q lacks %q", tc.first, got, tc.want)
		}
	}
}

func TestGitCacheConstructorsKeepStatesApart(t *testing.T) {
	if u := domain.NewGitCacheHit(mirrorFacts); u.Reason() != "" || u.FreeBytes() != 0 || u.Failed() || !u.Used() {
		t.Errorf("hit: %+v", u)
	}
	if u := domain.NewGitCacheSkipped(-5, false); u.FreeBytes() != 0 || u.Reason() != "" || u.Used() {
		t.Errorf("skipped: %+v", u)
	}
	if u := domain.NewGitCacheNotUsed("x"); u.Used() || u.Facts() != (domain.GitCacheFacts{}) {
		t.Errorf("not used: %+v", u)
	}
	if u := domain.NewGitCacheFilled(domain.GitCacheFacts{FillSeconds: 800}); u.Facts().FirstFillSeconds != 800 {
		t.Errorf("filled: first fill %v", u.Facts().FirstFillSeconds)
	}
	if (domain.GitCacheUse{}).Detail() != "" {
		t.Error("the zero value says something")
	}
}

func longPath(n int, tail string) domain.RepoPath {
	return domain.RepoPath(strings.Repeat("a", n) + tail)
}

func nameRepos() []domain.Repo {
	gh := func(p string) domain.Repo { return domain.Repo{Host: "github.com", Path: domain.RepoPath(p)} }
	gl := func(p string) domain.Repo { return domain.Repo{Host: "gitlab.example", Path: domain.RepoPath(p)} }
	lh := func(p domain.RepoPath) domain.Repo { return domain.Repo{Host: "localhost", Path: p} }
	return []domain.Repo{
		gh("example-org/shop-web"), gh("example-org/shop-web.git"), gh("example-org/shop-web.git/inner"), gh("example-org"),
		gh("example-org/shop_web"), gh("example-org/shop%web"), gh("example-org/shop web"), gh("example-org/shop_web/x"), gh("example-org/shop-web/sub"),
		gl("group/sub/project"), gl("group/sub/project/x"), gl("group/sub.git/project"), gl("group//project"),
		gl("../escape"), gl("./escape"), gl("a/%2E%2E"),
		{Host: "gitlab.example:8443", Path: "group/sub/project"},
		lh("ünï/čode"), lh("ünï/code"), lh(longPath(300, "/x")), lh(longPath(301, "/x")), lh(longPath(299, "b/x")),
	}
}

func checkSafeMount(t *testing.T, r domain.Repo, p string) {
	t.Helper()
	if !strings.HasPrefix(p, "/git-cache/") || !strings.HasSuffix(p, ".git") {
		t.Errorf("%v: odd mount %q", r, p)
	}
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 255 || strings.ContainsAny(seg, "\\: \x00") {
			t.Errorf("%v: bad segment %q in %q", r, seg, p)
		}
	}
}

func checkNoNesting(t *testing.T, paths map[string]domain.Repo) {
	t.Helper()
	for p := range paths {
		for q := range paths {
			if strings.HasPrefix(q, p+"/") {
				t.Errorf("mount %q sits inside mount %q", q, p)
			}
		}
	}
}

func checkVolume(t *testing.T, r domain.Repo, v string) {
	t.Helper()
	if !strings.HasPrefix(v, "moor-git-2000000000-") || len(v) != len("moor-git-2000000000-")+16 {
		t.Errorf("%v: odd volume %q", r, v)
	}
}

func TestMirrorNames(t *testing.T) {
	paths, vols := map[string]domain.Repo{}, map[string]domain.Repo{}
	for _, r := range nameRepos() {
		p, v := domain.MirrorMount(r), domain.MirrorVolume("moor", "2000000000", r)
		if other, dup := paths[p]; dup {
			t.Errorf("%v and %v share the mount %q", r, other, p)
		}
		if other, dup := vols[v]; dup {
			t.Errorf("%v and %v share the volume %q", r, other, v)
		}
		paths[p], vols[v] = r, r
		checkSafeMount(t, r, p)
		checkVolume(t, r, v)
	}
	checkNoNesting(t, paths)
}

func TestMirrorNamesIgnoreCaseAndRoundTrip(t *testing.T) {
	a, b := domain.Repo{Host: "GitHub.com", Path: "Example-Org/Shop-Web"}, domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	if domain.MirrorMount(a) != domain.MirrorMount(b) || domain.MirrorVolume("p", "1", a) != domain.MirrorVolume("p", "1", b) {
		t.Error("one repository got two mirrors")
	}
	if got := domain.MirrorMount(b); got != "/git-cache/github.com/example-org/shop-web.git" {
		t.Errorf("mount = %q", got)
	}
	if domain.MirrorVolume("moor", "1", b) == domain.MirrorVolume("other", "1", b) {
		t.Error("two products share a volume")
	}
	if domain.MirrorVolume("moor", "1000", b) == domain.MirrorVolume("moor", "2000000000", b) {
		t.Error("mirrors of two Box uids share a volume")
	}
	if got, ok := domain.RepoOfMirrorKey(domain.MirrorKey(a)); !ok || got != b {
		t.Errorf("round trip: %v, %v", got, ok)
	}
	for _, bad := range []string{"", "github.com", "/x", "github.com/"} {
		if _, ok := domain.RepoOfMirrorKey(bad); ok {
			t.Errorf("%q read as a repository", bad)
		}
	}
}

func TestMirrorStateFile(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	want := domain.MirrorState{Branch: "main", Tip: "8d1e04f", FirstFillSeconds: 802.25, FilledAt: at, RefreshedAt: at.Add(time.Hour)}
	got, err := domain.ParseMirrorState(want.Encode())
	if err != nil || got != want {
		t.Errorf("round trip: %+v, %v", got, err)
	}
	for _, bad := range []string{"", "moor-mirror 2\n", "branch main\n", "moor-mirror 1\nfilled-at yesterday\n", "moor-mirror 1\nfirst-fill-seconds x\n"} {
		if _, err := domain.ParseMirrorState(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestGitCacheLimits(t *testing.T) {
	lim := domain.DefaultGitCacheLimits()
	if !lim.LowOnSpace(5<<30-1) || lim.LowOnSpace(5<<30) || (domain.GitCacheLimits{}).LowOnSpace(0) {
		t.Error("free floor")
	}
	if lim.TooManyPacks(20) || !lim.TooManyPacks(21) || (domain.GitCacheLimits{}).TooManyPacks(999) {
		t.Error("pack bound")
	}
}

func TestMirrorRowLine(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	row := domain.MirrorRow{Branch: "main", Tip: "8d1e04f9", SizeBytes: 84_000_000, FilledAt: now.Add(-72 * time.Hour), RefreshedAt: now.Add(-2 * time.Hour)}
	if got, want := row.Line(now), "84.0 MB, main at 8d1e04f, fetched 2 hours ago, not used yet"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	row.UsedAt = now.Add(-30 * time.Minute)
	if got, want := row.Line(now), "84.0 MB, main at 8d1e04f, fetched 2 hours ago, last used 30 minutes ago"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	row.Failure = "disk full\nwhile writing"
	if got, want := row.Line(now), "Failed: disk full while writing"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

type removal struct {
	name   string
	reason domain.MirrorRemovalReason
}

var (
	removalNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	removalDay = 24 * time.Hour
	removalLim = domain.GitCacheLimits{UnusedFor: 30 * removalDay, Budget: 100}
)

func removalRepo(name string) domain.Repo {
	return domain.Repo{Host: "github.com", Path: domain.RepoPath("org/" + name)}
}

func removalRow(name, machine string, size int64, usedDaysAgo int) domain.MirrorRow {
	return domain.MirrorRow{
		Repo: removalRepo(name), Machine: domain.RunnerID(machine), SizeBytes: size,
		FilledAt: removalNow.Add(-100 * removalDay), UsedAt: removalNow.Add(-time.Duration(usedDaysAgo) * removalDay),
	}
}

func removalAll(names ...string) []domain.Repo {
	out := []domain.Repo{}
	for _, n := range names {
		out = append(out, removalRepo(n))
	}
	return out
}

type removalCase struct {
	name    string
	rows    []domain.MirrorRow
	allowed []domain.Repo
	lim     domain.GitCacheLimits
	want    []removal
}

func removalCases() []removalCase {
	row, all := removalRow, removalAll
	never := domain.MirrorRow{Repo: removalRepo("a"), Machine: "m1", SizeBytes: 10, FilledAt: removalNow.Add(-31 * removalDay)}
	return []removalCase{
		{"nothing to do", []domain.MirrorRow{row("a", "m1", 10, 1), row("b", "m1", 10, 29)}, all("a", "b"), removalLim, nil},
		{"unused for the limit", []domain.MirrorRow{row("a", "m1", 10, 30), row("b", "m1", 10, 29)}, all("a", "b"), removalLim, []removal{{"a", domain.RemoveUnused}}},
		{"repository left the app", []domain.MirrorRow{row("a", "m1", 10, 1), row("b", "m1", 10, 1)}, all("b"), removalLim, []removal{{"a", domain.RemoveLeftApp}}},
		{"left beats unused", []domain.MirrorRow{row("a", "m1", 10, 90)}, all(), removalLim, []removal{{"a", domain.RemoveLeftApp}}},
		{"unknown list judges no one", []domain.MirrorRow{row("a", "m1", 10, 1)}, nil, removalLim, nil},
		{
			"over budget goes oldest first",
			[]domain.MirrorRow{row("a", "m1", 60, 5), row("b", "m1", 60, 9), row("c", "m1", 60, 7)},
			all("a", "b", "c"), removalLim,
			[]removal{{"b", domain.RemoveOverBudget}, {"c", domain.RemoveOverBudget}},
		},
		{
			"budget counts only what stays",
			[]domain.MirrorRow{row("a", "m1", 60, 40), row("b", "m1", 60, 9), row("c", "m1", 30, 7)},
			all("a", "b", "c"), removalLim,
			[]removal{{"a", domain.RemoveUnused}},
		},
		{"at the budget stays", []domain.MirrorRow{row("a", "m1", 50, 5), row("b", "m1", 50, 9)}, all("a", "b"), removalLim, nil},
		{"budget is per machine", []domain.MirrorRow{row("a", "m1", 60, 5), row("a", "m2", 60, 5)}, all("a"), removalLim, nil},
		{"a never-used mirror ages from its fill", []domain.MirrorRow{never}, all("a"), removalLim, []removal{{"a", domain.RemoveUnused}}},
		{"no limits no removals", []domain.MirrorRow{row("a", "m1", 1<<40, 900)}, all("a"), domain.GitCacheLimits{}, nil},
	}
}

func TestMirrorRemovals(t *testing.T) {
	for _, tc := range removalCases() {
		var got []removal
		for _, g := range domain.MirrorRemovals(tc.rows, tc.allowed, removalNow, tc.lim) {
			got = append(got, removal{strings.TrimPrefix(string(g.Row.Repo.Path), "org/"), g.Reason})
			if g.Why == "" {
				t.Errorf("%s: no words for %v", tc.name, g.Row.Repo)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestMirrorRemovalsLeavesInputAndSaysWhy(t *testing.T) {
	rows := []domain.MirrorRow{removalRow("b", "m1", 60, 5), removalRow("a", "m1", 60, 45)}
	got := domain.MirrorRemovals(rows, removalAll("a", "b"), removalNow, removalLim)
	if rows[0].Repo != removalRepo("b") {
		t.Error("input reordered")
	}
	if len(got) != 1 || got[0].Why != "unused for 45 days, the limit is 30" {
		t.Errorf("why: %+v", got)
	}
}
