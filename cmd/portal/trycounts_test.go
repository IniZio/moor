package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// countsRow is a row of a Try's JSON with what its arm made, null where the row does not know.
type countsRow struct {
	Arm          string `json:"arm"`
	Task         string `json:"task"`
	Tasks        int    `json:"tasks"`
	Commits      *int   `json:"commits"`
	PullRequests *int   `json:"pull_requests"`
	Proposals    *int   `json:"proposals"`
}

// countsRig is Try 1 of two arms. The candidate's first task, 201, started 202; its copies hold, in shop-web, the task's
// own repository, 2 branches of 3 and 1 commits and 1 pull request, and in shop-lib 1 branch of 2 commits; 202 kept one
// proposal and 201 none. The baseline's one task, 203, made nothing.
func countsRig(t *testing.T) *tryRig {
	t.Helper()
	r := newTryRig(t)
	r.app.seed(armTaskAt("201", "201", 0, 20), startedInArm("202", "201", "201", 5, 15), armTaskAt("203", "203", 0, 8))
	db, ctx := r.app.store(), context.Background()
	web := domain.ShadowMade{
		Branches: []domain.ShadowBranch{{Name: "deps/a", SHA: "a1", Subjects: []string{"one", "two", "three"}}, {Name: "deps/b", SHA: "b1", Subjects: []string{"four"}}},
		Pulls:    []domain.ShadowPull{{Number: 91, Title: "Bump lodash", Head: "deps/a", Base: "main"}},
	}
	lib := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "deps/c", SHA: "c1", Subjects: []string{"five", "six"}}}}
	for repo, made := range map[domain.Repo]domain.ShadowMade{shopWeb: web, shopLib: lib} {
		if _, err := db.SaveCopy(ctx, "201", repo, 0, domain.CopySaved{Made: made}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := db.KeepProposal(ctx, domain.KeptProposal{Task: "202", Key: "docs", Text: "Describe the check"}); err != nil {
		t.Fatal(err)
	}
	startTryOf(t, r, domain.TryTask{Task: "201", Arm: "cand", Case: "example-org/shop-web"}, domain.TryTask{Task: "203", Arm: "base", Case: "example-org/shop-web"})
	return r
}

// startTryOf stores Try 1 over the tasks.
func startTryOf(t *testing.T, r *tryRig, tasks ...domain.TryTask) {
	t.Helper()
	start := domain.TryStart{Spec: "Dependency check", N: 1, Change: domain.HomeRefs{Ref: "tighter-prompt", BaseRef: "main"}}
	if _, err := r.app.store().AddTry(context.Background(), domain.HomeTry{TryStart: start, By: "Mia", Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
}

func countsJSON(t *testing.T, b *browser) []countsRow {
	t.Helper()
	var got struct{ Rows []countsRow }
	rep := b.call(get("", "/api/tries/1"))
	if err := json.Unmarshal([]byte(rep.body), &got); err != nil || rep.code != http.StatusOK {
		t.Fatalf("the Try's JSON: %d %v %s", rep.code, err, rep.body)
	}
	return got.Rows
}

func countsRowOf(t *testing.T, rows []countsRow, arm string) countsRow {
	t.Helper()
	i := slices.IndexFunc(rows, func(r countsRow) bool { return r.Arm == arm })
	if i < 0 {
		t.Fatalf("rows %+v hold no %s row", rows, arm)
	}
	return rows[i]
}

func intIs(p *int, want int) bool { return p != nil && *p == want }

// A row of a Try says how many tasks its arm ran, and how many commits, pull requests and proposals it made on its
// copies, over every repository of the copies and the proposals of every task of the arm.
func TestTheJSONOfATryCountsWhatEachArmMade(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	rows := countsJSON(t, r.as(homeWriter))
	cand, base := countsRowOf(t, rows, "cand"), countsRowOf(t, rows, "base")
	if cand.Tasks != 2 || !intIs(cand.Commits, 6) || !intIs(cand.PullRequests, 1) || !intIs(cand.Proposals, 1) {
		t.Errorf("the candidate row is %+v, want 2 tasks, 6 commits (3 and 1 and 2, not 3 branches), 1 pull request and 1 proposal", cand)
	}
	if base.Tasks != 1 || !intIs(base.Commits, 0) || !intIs(base.PullRequests, 0) || !intIs(base.Proposals, 0) {
		t.Errorf("the baseline row is %+v, want 1 task and 0, 0, 0 made", base)
	}
}

// pageCounts reads the count cells of the rows of the Try's page by the task of the arm: each cell's kind, as the
// page names it in data-count, mapped to the cell's node.
func pageCounts(t *testing.T, body string) map[string]map[string]*html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]*html.Node{}
	for _, row := range htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "data-row") != "" }) {
		cells := map[string]*html.Node{}
		for _, c := range htmlFind(row, func(n *html.Node) bool { return htmlAttr(n, "data-count") != "" }) {
			cells[htmlAttr(c, "data-count")] = c
		}
		out[htmlAttr(row, "data-row")] = cells
	}
	return out
}

func htmlFind(n *html.Node, keep func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	if n.Type == html.ElementNode && keep(n) {
		out = append(out, n)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, htmlFind(c, keep)...)
	}
	return out
}

func htmlAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// htmlWords is the text under n, as a person reads it: its words with single spaces.
func htmlWords(n *html.Node) string {
	return strings.Join(strings.Fields(htmlText(n)), " ")
}

func htmlText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// hasDiffLine reads a line through whatever elements hold its sign, its indent and its text, so a change of them fails no test.
func (r reply) hasDiffLine(t *testing.T, kind, line string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(r.body))
	if err != nil {
		t.Fatalf("the page does not parse: %v", err)
	}
	var read []string
	for _, row := range htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "data-diff") == kind }) {
		read = append(read, htmlText(row))
	}
	if !slices.Contains(read, line) {
		t.Errorf("no %s line of a diff reads %q, they read %q", kind, line, read)
	}
}

func htmlMuted(n *html.Node) bool {
	return n != nil && slices.Contains(strings.Fields(htmlAttr(n, "class")), "text-faint")
}

func htmlLinks(n *html.Node) []*html.Node {
	if n == nil {
		return nil
	}
	return htmlFind(n, func(n *html.Node) bool { return n.Data == "a" })
}

func TestThePageOfATryNamesTheCountsOfEachArmInWordsAndMutesTheZeros(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	page := r.as(homeWriter).call(get("", "/tries/1"))
	page.has(t, http.StatusOK)
	rows := pageCounts(t, page.body)
	for _, tc := range []struct {
		task  string
		words map[string]string
		muted []string
	}{
		{"201", map[string]string{"tasks": "2 tasks", "commits": "6 commits", "pull requests": "1 pull request", "proposals": "1 proposal"}, nil},
		{"203", map[string]string{"tasks": "1 task", "commits": "0 commits", "pull requests": "0 pull requests", "proposals": "0 proposals"}, []string{"commits", "pull requests", "proposals"}},
	} {
		for kind, want := range tc.words {
			checkCount(t, tc.task, kind, rows[tc.task][kind], want, slices.Contains(tc.muted, kind))
		}
	}
}

// checkCount says what the count cell of a row reads and whether it is muted.
func checkCount(t *testing.T, task, kind string, c *html.Node, want string, muted bool) {
	t.Helper()
	if c == nil {
		t.Errorf("row %s has no %s count", task, kind)
		return
	}
	if got := htmlWords(c); got != want {
		t.Errorf("row %s %s count reads %q, want %q", task, kind, got, want)
	}
	if htmlMuted(c) != muted {
		t.Errorf("row %s %s count muted is %v, want %v", task, kind, htmlMuted(c), muted)
	}
}

// countLinks maps each count of a row of the Try's page, by kind, to the addresses it links to.
func countLinks(cells map[string]*html.Node) map[string][]string {
	out := map[string][]string{}
	for kind, c := range cells {
		for _, a := range htmlLinks(c) {
			out[kind] = append(out[kind], htmlAttr(a, "href"))
		}
	}
	return out
}

// Each count above zero of an arm links to the Try tab of the arm's first task, with no fragment; a count of zero is
// plain text, and the links of one arm never name the task of the other.
func TestEachCountAboveZeroOfAnArmLinksToTheTryTabOfTheFirstTaskOfThatArmAndAZeroDoesNot(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	rows := pageCounts(t, r.as(homeWriter).call(get("", "/tries/1")).body)
	if len(rows) != 2 {
		t.Fatalf("the page has the rows of tasks %v, want 201 and 203", rows)
	}
	cand, base := countLinks(rows["201"]), countLinks(rows["203"])
	wantCand := map[string][]string{
		"tasks":         {"/tasks/201/try"},
		"commits":       {"/tasks/201/try"},
		"pull requests": {"/tasks/201/try"},
		"proposals":     {"/tasks/201/try"},
	}
	if !reflect.DeepEqual(cand, wantCand) {
		t.Errorf("the links of the candidate row are %v, want %v", cand, wantCand)
	}
	if want := map[string][]string{"tasks": {"/tasks/203/try"}}; !reflect.DeepEqual(base, want) {
		t.Errorf("the links of the baseline row are %v, want %v: its zero counts are plain numbers", base, want)
	}
	if hrefsHolding(cand, "#") || hrefsHolding(base, "#") {
		t.Errorf("a link of a count holds a fragment, which does nothing on a first load: %v %v", cand, base)
	}
	if hrefsHolding(cand, "203") {
		t.Errorf("a link of the candidate row names the task of the baseline: %v", cand)
	}
	if hrefsHolding(base, "201") || hrefsHolding(base, "202") {
		t.Errorf("a link of the baseline row names a task of the candidate: %v", base)
	}
}

// hrefsHolding says one of the links, of any kind of count, holds s.
func hrefsHolding(links map[string][]string, s string) bool {
	return slices.ContainsFunc(slices.Concat(slices.Collect(maps.Values(links))...), func(h string) bool { return strings.Contains(h, s) })
}

// A count's link answers 200 with the Try pane drawn: GET the link of each kind of count and the body holds the three
// panels, each once.
func TestTheLinkOfEachCountOfAnArmAnswersWithTheTryPaneAndItsThreePanels(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	b := r.as(libWriter)
	cells := pageCounts(t, b.call(get("", "/tries/1")).body)["201"]
	for _, kind := range []string{"tasks", "commits", "pull requests", "proposals"} {
		links := htmlLinks(cells[kind])
		if len(links) != 1 {
			t.Errorf("the %s count has %d links, want 1", kind, len(links))
			continue
		}
		path := htmlAttr(links[0], "href")
		page := b.call(get("", path))
		page.has(t, http.StatusOK)
		doc, err := html.Parse(strings.NewReader(page.body))
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"arm-tasks", "arm-made", "arm-proposals"} {
			if got := htmlFind(doc, func(n *html.Node) bool { return htmlAttr(n, "id") == id }); len(got) != 1 {
				t.Errorf("GET %s holds %d elements with id %q, want 1", path, len(got), id)
			}
		}
	}
}

// A row no Try measured knows its tasks and nothing else: the tasks count is the one link, and the other counts are
// dashes.
func TestARowOfATryBeforeCopiesLinksItsTasksCountAndNothingElse(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.app.seed(fromSpec(seeded("301", 1, domain.Done, "Mia"), "dependency-check"))
	startTryOf(t, r, domain.TryTask{Task: "301", Arm: "cand", Case: "example-org/shop-web"})
	cells := pageCounts(t, r.as(homeWriter).call(get("", "/tries/1")).body)["301"]
	if want := map[string][]string{"tasks": {"/tasks/301/try"}}; !reflect.DeepEqual(countLinks(cells), want) {
		t.Errorf("the links of the row are %v, want %v", countLinks(cells), want)
	}
}

func TestThePageOfAMeasuredTryHoldsTheSentenceThatNothingReachedGitHub(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	r.as(homeWriter).call(get("", "/tries/1")).has(t, http.StatusOK, "Nothing here reached GitHub.")
}

// What an arm made in the repository the reader does not see is counted all the same: one reader sees shop-web alone and
// the other shop-web and shop-lib, and the page and the JSON of both give 6 commits.
func TestAReaderWhoDoesNotSeeARepositoryOfTheCopiesGetsTheSameCounts(t *testing.T) {
	t.Parallel()
	r := countsRig(t)
	for _, u := range []struct {
		name string
		user githubtest.User
	}{{"mia", homeWriter}, {"lib", libWriter}} {
		b := r.as(u.user)
		cand := countsRowOf(t, countsJSON(t, b), "cand")
		if !intIs(cand.Commits, 6) || !intIs(cand.PullRequests, 1) || !intIs(cand.Proposals, 1) {
			t.Errorf("%s: the candidate row is %+v, want 6 commits, 1 pull request, 1 proposal", u.name, cand)
		}
		cells := pageCounts(t, b.call(get("", "/tries/1")).body)["201"]
		if got := htmlWords(cells["commits"]); got != "6 commits" {
			t.Errorf("%s: the page reads %q, want 6 commits", u.name, got)
		}
	}
}

// A Try from before copies has tasks with no arm run: its rows do not know what they made.
func TestARowOfATryBeforeCopiesDoesNotKnowWhatItMadeAndTheNoteDoesNotClaimNothingReachedGitHub(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	old := fromSpec(seeded("301", 1, domain.Done, "Mia"), "dependency-check")
	r.app.seed(old)
	startTryOf(t, r, domain.TryTask{Task: "301", Arm: "cand", Case: "example-org/shop-web"})
	b := r.as(homeWriter)
	rows := countsJSON(t, b)
	if len(rows) != 1 || rows[0].Tasks != 1 || rows[0].Commits != nil || rows[0].PullRequests != nil || rows[0].Proposals != nil {
		t.Errorf("rows %+v, want one of 1 task with commits, pull requests and proposals null", rows)
	}
	page := b.call(get("", "/tries/1"))
	page.has(t, http.StatusOK)
	page.lacks(t, "Nothing here reached GitHub.", "0 commits")
	cells := pageCounts(t, page.body)["301"]
	if got := htmlWords(cells["tasks"]); got != "1 task" {
		t.Errorf("the tasks count reads %q, want 1 task", got)
	}
	for _, kind := range []string{"commits", "pull requests", "proposals"} {
		if got := htmlWords(cells[kind]); got != "-" {
			t.Errorf("the %s count of a row that is not measured reads %q, want -", kind, got)
		}
	}
}
