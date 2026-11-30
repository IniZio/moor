package github

import (
	"net/url"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// FileURL is the page of a file of repo at commit, and gives false for a repository that is not on GitHub or a
// part that is missing.
func (*Adapter) FileURL(repo domain.Repo, commit domain.Commit, file string) (string, bool) {
	if repo.Host != domain.DefaultRepoHost || repo.Path == "" || commit == "" || file == "" {
		return "", false
	}
	segments := strings.Split(file, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return "https://" + string(repo.Host) + "/" + string(repo.Path) + "/blob/" + url.PathEscape(string(commit)) + "/" + strings.Join(segments, "/"), true
}
