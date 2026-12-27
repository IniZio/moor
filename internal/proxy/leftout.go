package proxy

import (
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// markLeftOut marks the refusal of a git fetch of repo when the task's read set left repo out, a public submodule the
// App's installation does not cover. The fetch stays refused. The mark lets the checkout leave that submodule out.
func markLeftOut(out *http.Response, pol *domain.Policy, action string, repo domain.Repo) {
	if action == gitClone && pol.LeavesOut(repo) {
		out.Header.Set(domain.LeftOutHeader, "public submodule")
	}
}
