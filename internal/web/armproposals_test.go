package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func savedTaskOf(file string) (name, href string) {
	return "Regression check", "/task-specs/" + strings.TrimSuffix(strings.TrimPrefix(file, domain.SavedSpecDir), ".yaml")
}

func filesProposal(text string, paths ...string) domain.KeptProposal {
	p := domain.KeptProposal{Text: text}
	for _, path := range paths {
		p.Files = append(p.Files, domain.ProposedFile{Path: path, Text: "body of " + path})
	}
	return p
}

func headCount(t *testing.T, html string) string {
	t.Helper()
	m := regexp.MustCompile(`<b>Proposals</b>\s*<span[^>]*>([^<]*)</span>`).FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	return m[1]
}

func TestAProposalOfTwoFilesShowsItsRepositoryTextAndPathsInOrder(t *testing.T) {
	v := armProposalsOf([]domain.KeptProposal{
		filesProposal("Add the cover filter case to the project map.", "cases/cover-filter.md", "map/index.md"),
	}, "oursky/os-agent", true, savedTaskOf)
	html := renderOf(t, armProposalsPanel(v))
	for _, want := range []string{"Change of 2 files", "oursky/os-agent", "Add the cover filter case to the project map.", "cases/cover-filter.md, map/index.md"} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %q:\n%s", want, html)
		}
	}
	if got := headCount(t, html); got != "1" {
		t.Errorf("head count = %q, want 1 (one proposal of two files)", got)
	}
}

func TestTheHeadCountIsTheNumberOfProposals(t *testing.T) {
	v := armProposalsOf([]domain.KeptProposal{
		filesProposal("one", "a.md"),
		{Text: "two", Spec: &domain.SpecChange{File: "tasks/regression-check.yaml", Base: 3, Text: "prompt: x"}},
		filesProposal("three", "b.md", "c.md"),
	}, "oursky/os-agent", true, savedTaskOf)
	if got := headCount(t, renderOf(t, armProposalsPanel(v))); got != "3" {
		t.Errorf("head count = %q, want 3", got)
	}
}

func TestAProposalOfOneFileReadsChangeOfOneFile(t *testing.T) {
	v := armProposalsOf([]domain.KeptProposal{filesProposal("Fix a path.", "map/index.md")}, "oursky/os-agent", true, savedTaskOf)
	html := renderOf(t, armProposalsPanel(v))
	if !strings.Contains(html, "Change of 1 file<") {
		t.Errorf("panel lacks \"Change of 1 file\":\n%s", html)
	}
	if strings.Contains(html, "1 files") {
		t.Errorf("panel says \"1 files\":\n%s", html)
	}
}

func TestAChangeToASavedTaskLinksItAndIsNotAChangeOfFiles(t *testing.T) {
	v := armProposalsOf([]domain.KeptProposal{
		{Text: "Ask for a screenshot of each new filter state.", Spec: &domain.SpecChange{File: "tasks/regression-check.yaml", Base: 3, Text: "prompt: x"}},
	}, "oursky/os-agent", true, savedTaskOf)
	html := renderOf(t, armProposalsPanel(v))
	if !strings.Contains(html, "Edit of saved task") || !strings.Contains(html, "Ask for a screenshot of each new filter state.") {
		t.Errorf("panel lacks its title or text:\n%s", html)
	}
	if !regexp.MustCompile(`<a [^>]*href="/task-specs/regression-check"[^>]*>Regression check</a>`).MatchString(html) {
		t.Errorf("panel lacks the link to the saved task:\n%s", html)
	}
	if strings.Contains(html, "Change of") || strings.Contains(html, "oursky/os-agent") {
		t.Errorf("a saved task change is drawn as a change of files:\n%s", html)
	}
	if r := v.Rows[0]; r.Paths != "" || r.Target != "Regression check" || r.TargetHref != "/task-specs/regression-check" {
		t.Errorf("row = %+v", r)
	}
}

func TestAProposalToARepositoryNotSeenHidesItsTextAndPaths(t *testing.T) {
	v := armProposalsOf([]domain.KeptProposal{
		filesProposal("Secret reason of billing.", "billing/rates.md", "billing/plan.md"),
	}, "oursky/billing-api", false, savedTaskOf)
	if r := v.Rows[0]; r.Seen || r.Text != "" || r.Paths != "" || r.Target != "oursky/billing-api" {
		t.Errorf("row = %+v, want unseen, no text, no paths", r)
	}
	html := renderOf(t, armProposalsPanel(v))
	for _, want := range []string{"Change of 2 files", "oursky/billing-api", "No access"} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %q:\n%s", want, html)
		}
	}
	for _, bad := range []string{"Secret reason", "billing/rates.md", "billing/plan.md"} {
		if strings.Contains(html, bad) {
			t.Errorf("panel holds %q the reader may not see:\n%s", bad, html)
		}
	}
}

func TestNoProposalReadsNoProposalsAndShowsNoCount(t *testing.T) {
	html := renderOf(t, armProposalsPanel(armProposalsOf(nil, "oursky/os-agent", true, savedTaskOf)))
	if !strings.Contains(html, "No proposals.") {
		t.Errorf("panel lacks \"No proposals.\":\n%s", html)
	}
	if got := headCount(t, html); got != "" || regexp.MustCompile(`<b>Proposals</b>\s*<span`).MatchString(html) {
		t.Errorf("panel shows a count %q with no proposal:\n%s", got, html)
	}
}
