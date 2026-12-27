package proxy

import "github.com/IniZio/moor/internal/domain"

// Passes says whether pol lets method on path at host and port through, as the proxy judges a request it reads in full.
func Passes(pol domain.Policy, host string, port int, method domain.Method, path string) bool {
	return decide(&pol, host, port, method, path).pass != nil
}
