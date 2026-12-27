package proxy

import (
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// bare is a request no credential goes on, cut to what anyone could send to its host: it drops the header each
// credentialed rule on the host fills and any header that carries such a rule's placeholder. The forge then answers it
// as it answers anyone, so a public repository's read passes. Neither the placeholder, which GitHub answers with 401
// Bad credentials, nor a token the client wrote reaches a host whose credential the proxy owns.
func bare(r *http.Request, pol *domain.Policy, host string, port int) *http.Request {
	for _, rule := range covering(pol, host, port) {
		if rule.Credential == "" {
			continue
		}
		for name, ok := carries(r.Header, rule.Placeholder()); ok; name, ok = carries(r.Header, rule.Placeholder()) {
			r.Header.Del(name)
		}
		r.Header.Del(filled(rule.Inject))
	}
	return r
}

// filled is the header a rule's inject sets.
func filled(in domain.Inject) string {
	if h, ok := in.(domain.HeaderInject); ok {
		return h.Name
	}
	return "Authorization"
}
