package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheAppsReachNamesItsOrganisationAndLinksToItsInstallationSettings(t *testing.T) {
	t.Parallel()
	repo := func(path string) domain.Repo { return domain.Repo{Host: "github.com", Path: domain.RepoPath(path)} }
	one := []domain.Repo{repo("acme/web")}
	two := []domain.Repo{repo("acme/web"), repo("acme/docs")}
	many := []domain.Repo{repo("acme/web"), repo("acme/docs"), repo("beta/api")}
	const link = "https://github.com/apps/moor-bot/installations/new"
	tests := map[string]struct {
		repos      []domain.Repo
		slug       string
		text, link string
	}{
		"no repositories":       {nil, "moor-bot", "", ""},
		"one repository":        {one, "moor-bot", "Reaches 1 repository in acme.", link},
		"one organisation":      {two, "moor-bot", "Reaches 2 repositories in acme.", link},
		"several organisations": {many, "moor-bot", "Reaches 3 repositories in 2 GitHub organisations.", link},
		"no slug":               {two, "", "Reaches 2 repositories in acme.", ""},
		"no slug, several":      {many, "", "Reaches 3 repositories in 2 GitHub organisations.", ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			text, href := reachLine(tc.repos, tc.slug)
			if text != tc.text || href != tc.link {
				t.Errorf("reachLine = %q, %q; want %q, %q", text, href, tc.text, tc.link)
			}
		})
	}
}
