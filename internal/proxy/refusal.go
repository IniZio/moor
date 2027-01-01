package proxy

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// hostRefusal is the text of a request no rule allows: the commands that allow it for a held Box's shell, else the agent's.
func (p *Proxy) hostRefusal(pol *domain.Policy, r *http.Request, hp domain.HostPort) string {
	url, path := r.URL.Scheme+"://"+r.URL.Host+r.URL.EscapedPath(), r.URL.EscapedPath()
	if strings.HasPrefix(string(pol.Ungranted.Spec), domain.BoxSpecDir) && pol.Ungranted.Box != "" {
		return domain.BoxHostRefusal(pol.Ungranted.Box, p.cfg.Portal, domain.Method(r.Method), url, hp, path)
	}
	return domain.HostRefusal(pol.Ungranted.Spec, domain.Method(r.Method), url, hp, path)
}

// statusOfHost adds Proxy-Status to the answer to a request refused for its host.
func statusOfHost(resp *http.Response, reason domain.DenyReason, host string, port int) {
	if reason == domain.DenyHost || reason == domain.DenyRequest {
		resp.Header.Set("Proxy-Status", proxyStatus(host, port))
	}
}

// proxyStatus is the Proxy-Status header (RFC 9209) of a refused destination, which a client can read where it shows no body.
func proxyStatus(host string, port int) string {
	return `moor; error=destination_not_allowed; details="` + net.JoinHostPort(host, strconv.Itoa(port)) + `"`
}
