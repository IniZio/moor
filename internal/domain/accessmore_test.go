package domain_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// line reads "host[:port] ENTRY; ENTRY", or a host alone as the parser makes it.
func line(t *testing.T, s string) domain.HostAllow {
	t.Helper()
	hostText, rest, _ := strings.Cut(s, " ")
	h, err := domain.ParseHostPort(hostText)
	if err != nil {
		t.Fatal(err)
	}
	out := domain.HostAllow{Host: h, Allow: domain.DefaultHostAllow()}
	if rest == "" {
		return out
	}
	out.Allow = nil
	for _, text := range strings.Split(rest, "; ") {
		e, err := domain.ParseEntry(text)
		if err != nil {
			t.Fatal(err)
		}
		out.Allow = append(out.Allow, e)
	}
	return out
}

func lines(t *testing.T, ss ...string) []domain.HostAllow {
	out := make([]domain.HostAllow, len(ss))
	for i, s := range ss {
		out[i] = line(t, s)
	}
	return out
}

func TestHostsMoreSaysWhichLinesGiveMoreAccess(t *testing.T) {
	for _, c := range []struct {
		name     string
		was, now []string
		more     []string
	}{
		{"A line that removes a host gives no more access", []string{"a.example.com", "b.example.com"}, []string{"a.example.com"}, nil},
		{"The same lines in another order give no more access", []string{"a.example.com", "b.example.com GET /x"}, []string{"b.example.com GET /x", "a.example.com"}, nil},
		{"A new host gives more access", nil, []string{"a.example.com"}, []string{"a.example.com"}},
		{"A new entry on a known host gives more access", []string{"a.example.com GET /x"}, []string{"a.example.com GET /x; POST /x"}, []string{"a.example.com GET /x; POST /x"}},
		{"Dropping an entry gives no more access", []string{"a.example.com GET /x; POST /x"}, []string{"a.example.com POST /x"}, nil},
		{"Fewer methods on the same path give no more access", []string{"a.example.com GET|POST /x"}, []string{"a.example.com GET /x"}, nil},
		{"A read under a host alone gives no more access", []string{"a.example.com"}, []string{"a.example.com GET /x/{repo}"}, nil},
		{"A write under a host alone gives more access", []string{"a.example.com"}, []string{"a.example.com POST /x"}, []string{"a.example.com POST /x"}},
		{"A glob path counts as more", []string{"a.example.com GET /x/y"}, []string{"a.example.com GET /x/*"}, []string{"a.example.com GET /x/*"}},
		{"A glob path the old line has gives no more access", []string{"a.example.com GET /x/**"}, []string{"a.example.com GET /x/**"}, nil},
		{"A placeholder counts as more", []string{"a.example.com GET /x/shop"}, []string{"a.example.com GET /x/{repo}"}, []string{"a.example.com GET /x/{repo}"}},
		{"A host under a known wildcard with the same entries gives no more access", []string{"*.example.com GET /x"}, []string{"api.example.com GET /x"}, nil},
		{"A wildcard over a known host gives more access", []string{"api.example.com GET /x"}, []string{"*.example.com GET /x"}, []string{"*.example.com GET /x"}},
		{"A line with no entries under a line with entries gives more access", []string{"a.example.com GET /x"}, []string{"a.example.com"}, []string{"a.example.com"}},
		{"Another port on a known host gives more access", []string{"a.example.com"}, []string{"a.example.com:8443"}, []string{"a.example.com:8443"}},
		{"The same port written out gives no more access", []string{"a.example.com"}, []string{"a.example.com:443"}, nil},
		{"A known port under a known wildcard gives no more access", []string{"*.example.com:8443"}, []string{"api.example.com:8443"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := domain.HostsMore(lines(t, c.was...), lines(t, c.now...))
			if fmt.Sprint(got) != fmt.Sprint(lines(t, c.more...)) {
				t.Errorf("more %v, want %v", got, lines(t, c.more...))
			}
		})
	}
}
