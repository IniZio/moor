package proxy_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

type request struct {
	host   string
	port   int
	method domain.Method
	path   string
}

// hostLine reads "host[:port] ENTRY; ENTRY", a host alone as the parser makes it.
func hostLine(t *testing.T, s string) domain.HostAllow {
	t.Helper()
	hostText, rest, _ := strings.Cut(s, " ")
	h, err := domain.ParseHostPort(hostText)
	if err != nil {
		t.Fatal(err)
	}
	if rest == "" {
		return domain.HostAllow{Host: h, Allow: domain.DefaultHostAllow()}
	}
	line := domain.HostAllow{Host: h}
	for _, text := range strings.Split(rest, "; ") {
		e, err := domain.ParseEntry(text)
		if err != nil {
			t.Fatal(err)
		}
		line.Allow = append(line.Allow, e)
	}
	return line
}

func linePool(t *testing.T) []domain.HostAllow {
	var out []domain.HostAllow
	for _, h := range []string{"api.example.com", "*.example.com", "other.org", "api.example.com:8443"} {
		for _, allow := range []string{"", " GET /a/b", " GET|POST /a/*", " POST /a/b; GET /**", " GET /{repo}/x", " HEAD /**"} {
			out = append(out, hostLine(t, h+allow))
		}
	}
	return out
}

func requestPool() []request {
	var out []request
	for _, host := range []string{"api.example.com", "www.example.com", "other.org"} {
		for _, port := range []int{443, 8443} {
			out = append(out, requestsTo(host, port)...)
		}
	}
	return out
}

func requestsTo(host string, port int) []request {
	var out []request
	for _, m := range []domain.Method{"GET", "HEAD", "POST"} {
		for _, path := range []string{"/", "/a/b", "/a/c", "/shop/x", "/a/b/c"} {
			out = append(out, request{host, port, m, path})
		}
	}
	return out
}

func TestLinesThatGiveNoMorePassNoRequestTheOldLinesRefuse(t *testing.T) {
	pool, requests := linePool(t), requestPool()
	for i := range pool {
		for j := i; j < len(pool); j++ {
			wantNoWidening(t, []domain.HostAllow{pool[i], pool[j]}, pool, requests)
		}
	}
}

// wantNoWidening fails when a line of pool that HostsMore finds gives no more than was passes a request was refuses.
func wantNoWidening(t *testing.T, was, pool []domain.HostAllow, requests []request) {
	t.Helper()
	repo := domain.Repo{Host: "github.com", Path: "shop"}
	passes := func(hosts []domain.HostAllow, r request) bool {
		return proxy.Passes(domain.Policy{Repo: repo}.WithTaskHosts(hosts), r.host, r.port, r.method, r.path)
	}
	for _, n := range pool {
		now := []domain.HostAllow{n}
		if len(domain.HostsMore(was, now)) > 0 {
			continue
		}
		for _, r := range requests {
			if passes(now, r) && !passes(was, r) {
				t.Fatalf("%v gives no more than %v, yet passes %+v", n, was, r)
			}
		}
	}
}
