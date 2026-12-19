package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARequestUnderItsHostShowsItsMethodAndPathAndATunnelKeepsItsHost(t *testing.T) {
	for _, c := range []struct {
		b    domain.BlockedRequest
		want string
	}{
		{domain.BlockedRequest{Host: "registry.example.org", Port: 443, Method: "GET", Path: "/left-pad"}, "GET /left-pad"},
		{domain.BlockedRequest{Host: "db.example.com", Port: 5432, Method: "CONNECT"}, "db.example.com:5432 CONNECT"},
		{domain.BlockedRequest{Host: "registry.example.org", Port: 443}, "registry.example.org"},
	} {
		if got := shownRequest(c.b); got != c.want {
			t.Errorf("%+v shows %q, want %q", c.b, got, c.want)
		}
	}
}
