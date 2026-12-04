package proxy

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/elazarl/goproxy"

	"github.com/IniZio/moor/internal/domain"
)

// githubWeb is the host git reaches GitHub's repositories on.
const githubWeb = "github.com"

// gitServices are the ends of the smart HTTP paths of a repository, after its owner/name and an optional .git.
var gitServices = []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"}

// shadowed is true for a request of a task a Try measures that its Try's shadow forge answers: git over HTTP of the
// task's own repository on GitHub, and GitHub's API about that repository or through GraphQL.
func shadowed(pol *domain.Policy, host, path string) bool {
	if !pol.ReadOnly || pol.Repo.Host != domain.DefaultRepoHost {
		return false
	}
	own, low := "/"+strings.ToLower(string(pol.Repo.Path)), strings.ToLower(path)
	switch host {
	case githubAPI:
		return strings.TrimSuffix(low, "/") == graphQLPath || low == "/repos"+own || strings.HasPrefix(low, "/repos"+own+"/")
	case githubWeb:
		rest, ok := strings.CutPrefix(low, own)
		return ok && slices.Contains(gitServices, strings.TrimPrefix(rest, ".git"))
	}
	return false
}

// toShadow sends the request to the portal's shadow forge of the task, under the proxy's own token, in place of the
// forge. A write the shadow does not simulate comes back refused with shadow_unsimulated, and is reported as the
// proxy's own refusals are.
func (p *Proxy) toShadow(host string, port int, path, rule string) goproxy.RoundTripper {
	return goproxy.RoundTripperFunc(func(r *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
		u, err := url.Parse(p.cfg.Portal + "/internal/shadow/" + url.PathEscape(p.cfg.Task) + "/" + host + r.URL.EscapedPath())
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not address the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		u.RawQuery = r.URL.RawQuery
		out := r.Clone(r.Context())
		out.URL, out.Host, out.RequestURI = u, u.Host, ""
		out.Header.Set("Authorization", "Bearer "+p.cfg.Token)
		resp, err := p.portalTransport().RoundTrip(out)
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not reach the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		if resp.Header.Get("X-Deny-Reason") == string(domain.DenyShadow) {
			go p.report(host, port, domain.Method(r.Method), path, verdict{reason: domain.DenyShadow, rule: rule, advice: tryReadOnly})
		}
		return resp, nil
	})
}

func (p *Proxy) portalTransport() http.RoundTripper {
	if t := p.cfg.Client.Transport; t != nil {
		return t
	}
	return http.DefaultTransport
}
