package yamlfile_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func allowedHosts(t *testing.T, text string, host domain.HostPort, entry string) domain.RepoSpec {
	t.Helper()
	out, err := yamlfile.AllowRepoHost([]byte(text), host, entry)
	if err != nil {
		t.Fatalf("allow %s %s in %q: %v", host, entry, text, err)
	}
	spec, err := yamlfile.ParseRepoSpec(out)
	if err != nil {
		t.Fatalf("the result does not read back: %v\n%s", err, out)
	}
	return spec
}

func entriesOf(spec domain.RepoSpec, host domain.HostPort) []string {
	for _, h := range spec.Hosts {
		if h.Host == host {
			var out []string
			for _, e := range h.Allow {
				out = append(out, e.String())
			}
			return out
		}
	}
	return nil
}

func TestAllowRepoHostAddsAHostToAnEmptySpecAndKeepsTheRest(t *testing.T) {
	redis := domain.HostPort{Host: "download.redis.io", Port: 443}
	for _, text := range []string{"", "setup: make setup\n"} {
		spec := allowedHosts(t, text, redis, domain.AnyText)
		if !slices.ContainsFunc(spec.Hosts, func(h domain.HostAllow) bool { return h.Host == redis && len(h.Allow) == 0 }) {
			t.Errorf("from %q: hosts %+v, want the host alone", text, spec.Hosts)
		}
		if text != "" && spec.Setup != "make setup" {
			t.Errorf("setup %q was lost", spec.Setup)
		}
	}
}

func TestAllowRepoHostAddsAnEntryToTheHost(t *testing.T) {
	fonts := domain.HostPort{Host: "fonts.example.com", Port: 443}
	cases := map[string][]string{
		"":                             {"POST /css"},
		"hosts: [fonts.example.com]\n": nil,
		"hosts:\n  - fonts.example.com: [\"GET /a\"]\n":    {"GET /a", "POST /css"},
		"hosts:\n  - fonts.example.com: [\"POST /css\"]\n": {"POST /css"},
	}
	for text, want := range cases {
		if got := entriesOf(allowedHosts(t, text, fonts, "POST /css"), fonts); !slices.Equal(got, want) {
			t.Errorf("from %q: entries %v, want %v", text, got, want)
		}
	}
}
