package web

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const cacheStepName = "Use the git cache"

var cacheFacts = domain.GitCacheFacts{
	Branch: "main", Tip: "8d1e04f3a9c2b7e1d5f60a4b3c2d1e0f9a8b7c6d", FillSeconds: 0.4, FillBytes: 137_000,
	Packs: 3, SizeBytes: 84_000_000, FirstFillSeconds: 802,
}

var cacheCheckout = domain.MirrorCheckout{Seconds: 2.1, FetchedBytes: 137_000}

// cacheUses are one start of each outcome the Run page draws, with the mark its line gets.
var cacheUses = []struct {
	name   string
	use    domain.GitCacheUse
	failed bool
}{
	{"hit", domain.NewGitCacheHit(cacheFacts).Checked(cacheCheckout, domain.GitCacheLimits{}), false},
	{"first fill", domain.NewGitCacheFilled(domain.GitCacheFacts{Branch: "main", Tip: cacheFacts.Tip, FillSeconds: 802, FillBytes: 81_700_000}).Checked(cacheCheckout, domain.GitCacheLimits{}), false},
	{"broken", domain.NewGitCacheBroken("fatal: unable to read /git-cache/github.com/example-org/shop-web.git/objects/pack/pack-1.idx"), true},
	{"skipped", domain.NewGitCacheSkipped(3_200_000_000, false), false},
}

func setupWith(t *testing.T, s *script) []stepView {
	t.Helper()
	return partOf(t, buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(2, 0))), "setup").Steps
}

func cacheStepOf(t *testing.T, steps []stepView) (stepView, int) {
	t.Helper()
	for i, st := range steps {
		if st.Name == cacheStepName {
			return st, i
		}
	}
	t.Fatalf("no %q step in %+v", cacheStepName, steps)
	return stepView{}, 0
}

func TestASetupWithAGitCacheNoteShowsItsLineUnderTheCheckoutStepAsTheRunnerWroteIt(t *testing.T) {
	for _, tc := range cacheUses {
		t.Run(tc.name, func(t *testing.T) {
			steps := setupWith(t, (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, tc.use.Detail()))
			st, at := cacheStepOf(t, steps)
			if want := strings.Split(tc.use.Line(), "\n"); strings.Join(st.Log, "\n") != strings.Join(want, "\n") {
				t.Errorf("the step shows %q, want %q", st.Log, want)
			}
			if !strings.HasPrefix(steps[at-1].Name, "Check out ") {
				t.Errorf("the line follows %q, want the checkout step", steps[at-1].Name)
			}
		})
	}
}

func TestAGitCacheLineThatSaysNotUsedOrBrokenIsMarkedFailedAndTheRestAreDone(t *testing.T) {
	cases := append(cacheUses, struct {
		name   string
		use    domain.GitCacheUse
		failed bool
	}{"not used", domain.NewGitCacheNotUsed("fatal: could not read from remote repository"), true})
	for _, tc := range cases {
		steps := setupWith(t, (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, tc.use.Detail()))
		st, _ := cacheStepOf(t, steps)
		want := domain.GroupDone
		if tc.failed {
			want = domain.GroupFailed
		}
		if st.Mark != want {
			t.Errorf("%s: the step is %q, want %q", tc.name, st.Mark, want)
		}
	}
}

func TestAGitCacheReasonTooLongForOneLineKeepsItsFullSecondLine(t *testing.T) {
	reason := strings.Repeat("the remote end hung up unexpectedly ", 12)
	use := domain.NewGitCacheNotUsed(reason)
	st, _ := cacheStepOf(t, setupWith(t, (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, use.Detail())))
	if len(st.Log) != 2 || st.Log[0] != strings.Split(use.Line(), "\n")[0] || st.Log[1] != strings.TrimSpace(reason) {
		t.Errorf("the step shows %q, want the cut line then the whole reason", st.Log)
	}
}

func TestATaskWithNoGitCacheNoteShowsNoGitCacheStep(t *testing.T) {
	for _, steps := range [][]stepView{
		setupWith(t, (&script{id: "145"}).setUp()),
		setupWith(t, (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, "")),
	} {
		for _, st := range steps {
			if st.Name == cacheStepName || strings.Contains(strings.Join(st.Log, "\n"), "Git cache") {
				t.Errorf("a task with no git cache note shows %+v", st)
			}
		}
	}
}

func TestAGitCacheNoteDoesNotChangeTheOtherSetupSteps(t *testing.T) {
	plain := setupWith(t, (&script{id: "145"}).setUp())
	with := setupWith(t, (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, cacheUses[0].use.Detail()))
	_, at := cacheStepOf(t, with)
	rest := append(append([]stepView{}, with[:at]...), with[at+1:]...)
	if len(rest) != len(plain) {
		t.Fatalf("the steps are %d, want %d without the line", len(rest), len(plain))
	}
	for i := range plain {
		if rest[i].Name != plain[i].Name || rest[i].Mark != plain[i].Mark || rest[i].Dur != plain[i].Dur || strings.Join(rest[i].Log, "/") != strings.Join(plain[i].Log, "/") {
			t.Errorf("step %d is %+v, want %+v", i, rest[i], plain[i])
		}
	}
}

func TestTheSetupPartDrawsTheGitCacheLinesLikeTheOtherLinesAndCanBeSavedAsAPage(t *testing.T) {
	var steps []stepView
	for _, tc := range cacheUses {
		s := (&script{id: "145"}).setUp().note(sec(29), domain.PhaseGitCache, tc.use.Detail())
		st, _ := cacheStepOf(t, setupWith(t, s))
		st.Name = cacheStepName + " (" + tc.name + ")"
		steps = append(steps, st)
	}
	var page bytes.Buffer
	drawSteps(t, &page, steps)
	html := page.String()
	for _, tc := range cacheUses {
		if !strings.Contains(html, htmlEscape(strings.Split(tc.use.Line(), "\n")[0])) {
			t.Errorf("the page lacks the %s line", tc.name)
		}
	}
	if !strings.Contains(html, `aria-label="failed"`) || strings.Count(html, `data-mark="done"`) != 3 {
		t.Errorf("the page has %d done steps and failed=%v, want 3 done and one failed", strings.Count(html, `data-mark="done"`), strings.Contains(html, `aria-label="failed"`))
	}
	if dir := os.Getenv("GITCACHE_PAGE_DIR"); dir != "" {
		// Open every step and link the real stylesheet, so a browser shows the lines the way the portal does.
		doc := "<!doctype html><meta charset=utf-8><link rel=stylesheet href=static/app.css><body><main style=\"padding:24px\">" + strings.ReplaceAll(html, "<details ", "<details open ") + "</main>"
		if err := os.WriteFile(filepath.Join(dir, "S5-run-setup-lines.html"), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func drawSteps(t *testing.T, page *bytes.Buffer, steps []stepView) {
	t.Helper()
	for i, st := range steps {
		if err := stepRow(partSetup, i, st).Render(context.Background(), page); err != nil {
			t.Fatal(err)
		}
	}
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "'", "&#39;", "\"", "&quot;").Replace(s)
}
