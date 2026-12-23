package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func armRepo(path string) domain.Repo {
	return domain.Repo{Host: "github.com", Path: domain.RepoPath(path)}
}

func armBranch(name string, subjects ...string) domain.ShadowBranch {
	return domain.ShadowBranch{Name: name, Subjects: subjects}
}

// arm is the arm the tests read. Its own repository acme/shop has a new branch and a pull request, acme/home started
// with main and got three commits there, and acme/billing-api has a new branch the reader does not see.
func shopArm() domain.ArmMade {
	return domain.ArmMade{Repos: []domain.RepoMade{
		{Repo: armRepo("acme/billing-api"), Made: domain.ShadowMade{Branches: []domain.ShadowBranch{armBranch("secret-ledger", "Leak the ledger", "Hide the ledger")}}},
		{Repo: armRepo("acme/home"), Seeded: []string{"main"}, Made: domain.ShadowMade{Branches: []domain.ShadowBranch{armBranch("main", "Third", "Second", "First")}}},
		{Repo: armRepo("acme/shop"), Seeded: []string{"main"}, Made: domain.ShadowMade{
			Branches: []domain.ShadowBranch{armBranch("cover-filter", "Test the cover filter", "Add a cover filter flag")},
			Pulls: []domain.ShadowPull{{
				Number: 130, Title: "Cover the new filter", Head: "cover-filter", Base: "main",
				Comments: []domain.ShadowNote{{ID: 1}},
			}},
		}},
	}}
}

func notBilling(r domain.Repo) bool { return r.Path != "acme/billing-api" }

// noneOf fails for each word the markup of a panel holds, which a repository the reader does not see must not leak.
func noneOf(t *testing.T, html string, leaks ...string) {
	t.Helper()
	for _, leak := range leaks {
		if strings.Contains(html, leak) {
			t.Errorf("the panel leaks %q of a repository not seen:\n%s", leak, html)
		}
	}
}

func repoViewOf(t *testing.T, v armMadeView, name string) armRepoView {
	t.Helper()
	for _, r := range v.Repos {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no repository %s in %+v", name, v)
	return armRepoView{}
}

func TestTheSumsCountEveryRepositoryAndLeaveOutAPartThatIsZero(t *testing.T) {
	v := armMadeOf("2028", shopArm(), notBilling)
	if v.Sum != "7 commits · 1 pull request" {
		t.Errorf("the arm's Sum is %q, want %q", v.Sum, "7 commits · 1 pull request")
	}
	for name, want := range map[string]string{
		"acme/shop":        "1 branch · 2 commits · 1 pull request",
		"acme/home":        "3 commits",
		"acme/billing-api": "1 branch · 2 commits",
	} {
		if got := repoViewOf(t, v, name).Sum; got != want {
			t.Errorf("%s: Sum is %q, want %q", name, got, want)
		}
	}
	one := domain.ArmMade{Repos: []domain.RepoMade{{Repo: armRepo("acme/shop"), Made: domain.ShadowMade{Branches: []domain.ShadowBranch{armBranch("fix", "Only")}}}}}
	if got := armMadeOf("1", one, func(domain.Repo) bool { return true }).Sum; got != "1 commit" {
		t.Errorf("one commit: Sum is %q, want %q", got, "1 commit")
	}
	if got := repoViewOf(t, armMadeOf("1", one, func(domain.Repo) bool { return true }), "acme/shop").Sum; got != "1 branch · 1 commit" {
		t.Errorf("one commit on a new branch: repository Sum is %q, want %q", got, "1 branch · 1 commit")
	}
}

func TestABranchNotesItsCommitsAndSaysMovedOnlyWhenTheCopyStartedWithIt(t *testing.T) {
	v := armMadeOf("2028", shopArm(), notBilling)
	if got := repoViewOf(t, v, "acme/shop").Branches[0]; got.Name != "cover-filter" || got.Note != "2 commits" {
		t.Errorf("a new branch reads %+v, want cover-filter with the note %q", got, "2 commits")
	}
	if got := repoViewOf(t, v, "acme/home").Branches[0]; got.Name != "main" || got.Note != "moved by 3 commits" {
		t.Errorf("a moved branch reads %+v, want main with the note %q", got, "moved by 3 commits")
	}
	one := domain.ArmMade{Repos: []domain.RepoMade{
		{Repo: armRepo("acme/shop"), Seeded: []string{"main"}, Made: domain.ShadowMade{Branches: []domain.ShadowBranch{armBranch("main", "One"), armBranch("fix", "One")}}},
	}}
	b := repoViewOf(t, armMadeOf("1", one, notBilling), "acme/shop").Branches
	if b[0].Note != "moved by 1 commit" || b[1].Note != "1 commit" {
		t.Errorf("one commit reads %q on a moved branch and %q on a new one, want %q and %q", b[0].Note, b[1].Note, "moved by 1 commit", "1 commit")
	}
	if got, want := b[1].Subjects, []string{"One"}; !slices.Equal(got, want) {
		t.Errorf("Subjects are %v, want %v", got, want)
	}
	if got, want := repoViewOf(t, v, "acme/shop").Branches[0].Subjects, []string{"Test the cover filter", "Add a cover filter flag"}; !slices.Equal(got, want) {
		t.Errorf("Subjects are %v, want them as stored, %v", got, want)
	}
}

func TestABranchWithNoCommitsIsNotNotedAsZero(t *testing.T) {
	made := domain.ArmMade{Repos: []domain.RepoMade{
		{Repo: armRepo("acme/shop"), Seeded: []string{"main"}, Made: domain.ShadowMade{Branches: []domain.ShadowBranch{armBranch("main"), armBranch("fix")}}},
	}}
	b := repoViewOf(t, armMadeOf("1", made, notBilling), "acme/shop").Branches
	if b[0].Note != "moved" || b[1].Note != "no commits" {
		t.Errorf("a moved and a new branch with no commit read %q and %q, want %q and %q", b[0].Note, b[1].Note, "moved", "no commits")
	}
}

func TestAPullRequestLinksToItsPageInItsRepositoryOfTheTask(t *testing.T) {
	v := armMadeOf("2028", shopArm(), notBilling)
	pulls := repoViewOf(t, v, "acme/shop").Pulls
	if len(pulls) != 1 {
		t.Fatalf("the pull requests are %+v, want one", pulls)
	}
	want := armPullView{Label: "#130 Cover the new filter", Href: "/tasks/2028/shadow/acme/shop/pulls/130", Note: "cover-filter into main · 1 comment"}
	if pulls[0] != want {
		t.Errorf("the pull request is %+v, want %+v", pulls[0], want)
	}
	if other := armMadeOf("77", shopArm(), notBilling); repoViewOf(t, other, "acme/shop").Pulls[0].Href != "/tasks/77/shadow/acme/shop/pulls/130" {
		t.Errorf("another task's link is %q, want it to name task 77", repoViewOf(t, other, "acme/shop").Pulls[0].Href)
	}
	html := renderOf(t, armMadePanel(v))
	if !strings.Contains(html, `href="/tasks/2028/shadow/acme/shop/pulls/130"`) || !strings.Contains(html, "#130 Cover the new filter") {
		t.Errorf("the panel has no link %q reading %q:\n%s", "/tasks/2028/shadow/acme/shop/pulls/130", "#130 Cover the new filter", html)
	}
}

func TestANoteCountsCommentsAndReviewsAndLeavesOutZeroes(t *testing.T) {
	m := domain.ShadowMade{Pulls: []domain.ShadowPull{
		{Number: 1, Title: "A", Head: "a", Base: "main"},
		{Number: 2, Title: "B", Head: "b", Base: "main", Reviews: []domain.ShadowNote{{ID: 1}}},
		{Number: 3, Title: "C", Head: "c", Base: "main", Comments: []domain.ShadowNote{{ID: 1}, {ID: 2}}, Reviews: []domain.ShadowNote{{ID: 3}, {ID: 4}}},
	}}
	v := armMadeOf("1", domain.ArmMade{Repos: []domain.RepoMade{{Repo: armRepo("acme/shop"), Made: m}}}, notBilling)
	var got []string
	for _, p := range repoViewOf(t, v, "acme/shop").Pulls {
		got = append(got, p.Note)
	}
	want := []string{"a into main", "b into main · 1 review", "c into main · 2 comments · 2 reviews"}
	if !slices.Equal(got, want) {
		t.Errorf("the notes are %q, want %q", got, want)
	}
	if sum := v.Sum; sum != "3 pull requests" {
		t.Errorf("Sum is %q, want %q", sum, "3 pull requests")
	}
}

func TestARepositoryTheReaderDoesNotSeeHoldsOnlyItsNameAndCounts(t *testing.T) {
	v := armMadeOf("2028", shopArm(), notBilling)
	r := repoViewOf(t, v, "acme/billing-api")
	if r.Seen || r.Branches != nil || r.Pulls != nil {
		t.Errorf("the view of a repository not seen is %+v, want Seen false and no branch or pull request", r)
	}
	if !repoViewOf(t, v, "acme/shop").Seen || !repoViewOf(t, v, "acme/home").Seen {
		t.Error("a repository the reader sees is not Seen")
	}
	html := renderOf(t, armMadePanel(v))
	for _, want := range []string{"acme/billing-api", "1 branch · 2 commits", "No access"} {
		if !strings.Contains(html, want) {
			t.Errorf("the panel lacks %q:\n%s", want, html)
		}
	}
	noneOf(t, html, "secret-ledger", "Leak the ledger", "Hide the ledger")
	if n := strings.Count(html, "No access"); n != 1 {
		t.Errorf("the panel says No access %d times, want once, for the one repository not seen", n)
	}
}

func TestAPullRequestTitleOfARepositoryNotSeenIsNotInTheMarkup(t *testing.T) {
	m := shopArm()
	m.Repos[0].Made.Pulls = []domain.ShadowPull{{Number: 9, Title: "Rotate the billing keys", Head: "secret-ledger", Base: "main"}}
	html := renderOf(t, armMadePanel(armMadeOf("2028", m, notBilling)))
	noneOf(t, html, "Rotate the billing keys", "pulls/9", "secret-ledger")
	if sum := armMadeOf("2028", m, notBilling).Sum; sum != "7 commits · 2 pull requests" {
		t.Errorf("Sum is %q, want %q: it counts the repository not seen", sum, "7 commits · 2 pull requests")
	}
}

func TestThePanelNamesTheArmsSumAndEachRepositoryAndOnlyAReaderWhoSeesGetsTheLines(t *testing.T) {
	html := renderOf(t, armMadePanel(armMadeOf("2028", shopArm(), notBilling)))
	for _, want := range []string{"Made", "7 commits · 1 pull request", "Nothing here reached GitHub.", "acme/shop", "acme/home", "cover-filter", "moved by 3 commits", "Test the cover filter", "cover-filter into main · 1 comment"} {
		if !strings.Contains(html, want) {
			t.Errorf("the panel lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "0 pull") || strings.Contains(html, "0 branch") || strings.Contains(html, "0 commit") || strings.Contains(html, "1 commits") {
		t.Errorf("the panel shows a zero part or a wrong plural:\n%s", html)
	}
}

func TestAnArmThatMadeNothingSaysSoWithNoSum(t *testing.T) {
	v := armMadeOf("2028", domain.ArmMade{}, notBilling)
	if v.Sum != "" || len(v.Repos) != 0 {
		t.Errorf("the view is %+v, want no sum and no repository", v)
	}
	html := renderOf(t, armMadePanel(v))
	if !strings.Contains(html, "No commits or pull requests.") {
		t.Errorf("the panel lacks the line for an arm that made nothing:\n%s", html)
	}
	if strings.Contains(html, "·") || strings.Contains(html, "No access") {
		t.Errorf("the panel of an arm that made nothing holds a sum or a repository:\n%s", html)
	}
}
