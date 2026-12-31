package yamlfile_test

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func line(t *testing.T, host string, entries ...string) domain.HostAllow {
	t.Helper()
	h, err := domain.ParseHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	out := domain.HostAllow{Host: h, Allow: domain.DefaultHostAllow()}
	if len(entries) > 0 {
		out.Allow = nil
	}
	for _, s := range entries {
		e, err := domain.ParseEntry(s)
		if err != nil {
			t.Fatal(err)
		}
		out.Allow = append(out.Allow, e)
	}
	return out
}

func TestAllowBoxHostAddsTheHostAloneAndKeepsWhatAListedHostAllows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ doc, want string }{
		"no lines yet":   {"", "permissions:\n  hosts:\n    - fonts.example.com\n"},
		"no permissions": {"name: a\nprompt: Go\n", "name: a\nprompt: Go\npermissions:\n  hosts:\n    - fonts.example.com\n"},
		"flow hosts":     {"name: a\npermissions:\n  hosts: [docs.example.com]\n", "name: a\npermissions:\n  hosts:\n    - docs.example.com\n    - fonts.example.com\n"},
		"listed alone":   {"name: a\npermissions:\n  hosts:\n    - fonts.example.com\n", "name: a\npermissions:\n  hosts:\n    - fonts.example.com\n"},
		"listed with a path": {
			"name: a\npermissions:\n  hosts:\n    - fonts.example.com: [\"POST /x\"]\n",
			"name: a\npermissions:\n  hosts:\n    - fonts.example.com: [POST /x, GET|HEAD /**]\n",
		},
	} {
		got, err := yamlfile.AllowBoxHost([]byte(c.doc), line(t, "fonts.example.com"))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, c.want)
		}
	}
}

func TestAllowBoxHostJoinsARequestToAForgeHostsLine(t *testing.T) {
	t.Parallel()
	doc := "name: a\npermissions:\n  hosts:\n    - api.github.com: [\"GET /advisories/**\"]\n"
	got, err := yamlfile.AllowBoxHost([]byte(doc), line(t, "api.github.com", "GET /repos/a/b/dependabot/alerts"))
	want := "name: a\npermissions:\n  hosts:\n    - api.github.com: [GET /advisories/**, GET /repos/a/b/dependabot/alerts]\n"
	if err != nil || string(got) != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
}
