package domain_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHostRefusalNamesTheHostAndTheNarrowestHostsLine(t *testing.T) {
	ownLast := "Propose that line as a change to this task's stored prompt with the propose tool: call it with no arguments to read the stored prompt, then again with why, target task_spec and edits that set that line's key to its whole new value. List every refusal in this task: the refused tool\n"
	savedLast := "Propose it with the propose tool: call it with no arguments to read the saved task, then again with why, target task_spec and edits that set that line's key to its whole new value. List every refusal in this task: the refused tool\n"
	cases := []struct {
		name   string
		spec   domain.SpecName
		method domain.Method
		host   domain.HostPort
		url    string
		path   string
		want   string
	}{
		{
			"a GET, which the host alone allows", "task/7", "GET",
			domain.HostPort{Host: "example.com", Port: 443},
			"https://example.com/a", "/a",
			"moor refused GET https://example.com/a\n" +
				"host example.com: no task, repository or org rule allows GET /a on it\n" +
				"Narrowest line: permissions.hosts: [example.com]\n" + ownLast,
		},
		{
			"a POST, which needs its path", "cve-sweep", "POST",
			domain.HostPort{Host: "api.osv.dev", Port: 443},
			"https://api.osv.dev/v1/query", "/v1/query",
			"moor refused POST https://api.osv.dev/v1/query\n" +
				"host api.osv.dev: no task, repository or org rule allows POST /v1/query on it\n" +
				"Narrowest line: permissions.hosts: {api.osv.dev: [\"POST /v1/query\"]}\n" + savedLast,
		},
		{
			"a GET on the forge, where a host line names its path", "", "GET",
			domain.HostPort{Host: "api.github.com", Port: 443},
			"https://api.github.com/user", "/user",
			"moor refused GET https://api.github.com/user\n" +
				"host api.github.com: no task, repository or org rule allows GET /user on it\n" +
				"Narrowest line: permissions.hosts: {api.github.com: [\"GET /user\"]}\n" + ownLast,
		},
		{
			"another port", "task/7", "HEAD",
			domain.HostPort{Host: "example.com", Port: 8443},
			"https://example.com:8443/", "/",
			"moor refused HEAD https://example.com:8443/\n" +
				"host example.com:8443: no task, repository or org rule allows HEAD / on it\n" +
				"Narrowest line: permissions.hosts: [example.com:8443]\n" + ownLast,
		},
		{
			"a path no line can name", "task/7", "POST",
			domain.HostPort{Host: "example.com", Port: 443},
			"https://example.com/a*b", "/a*b",
			"moor refused POST https://example.com/a*b\n" +
				"host example.com: no task, repository or org rule allows POST /a*b on it\n" +
				"Narrowest line: none, a hosts line cannot name the path /a*b\n" + ownLast,
		},
	}
	for _, c := range cases {
		if got := domain.HostRefusal(c.spec, c.method, c.url, c.host, c.path); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func TestARefusalRecordNamesTheResourceAndTheGrantItLacks(t *testing.T) {
	cases := []struct {
		reason   domain.DenyReason
		resource domain.Resource
		grant    string
	}{
		{domain.DenyHost, domain.ResourceHost, "fonts.example.com"},
		{domain.DenyRequest, domain.ResourceHost, "fonts.example.com"},
		{domain.DenyAsk, domain.ResourceHost, "fonts.example.com"},
		{domain.DenyForge, domain.ResourceForge, "read"},
		{domain.DenyMerge, domain.ResourceForge, ""},
		{domain.DenyPush, domain.ResourceForge, ""},
		{domain.DenyProtected, domain.ResourceForge, ""},
		{domain.DenyShadow, domain.ResourceForge, ""},
		{domain.DenyShadowSlow, domain.ResourceForge, ""},
		{domain.DenyGraphQL, domain.ResourceForge, ""},
	}
	for _, c := range cases {
		h := domain.BlockedHit{Task: "1", Proxy: domain.BoxProxy, Host: "fonts.example.com", Port: 443, Method: "GET", Path: "/css", Reason: c.reason}.Classified()
		if h.Resource != c.resource || h.Grant != c.grant {
			t.Errorf("%s: resource %q grant %q, want %q %q", c.reason, h.Resource, h.Grant, c.resource, c.grant)
		}
	}
}

func TestAForgeCloneRefusalIsAReportTheStoreTakes(t *testing.T) {
	h := domain.CloneRefused("41", domain.Repo{Host: "github.com", Path: "example-org/docs-site"})
	want := domain.BlockedHit{
		Task: "41", Proxy: domain.DeskProxy, Host: "github.com", Port: 443, Method: domain.CloneMethod, Path: "/example-org/docs-site",
		Reason: domain.DenyForge, Resource: domain.ResourceForge, Grant: "read",
	}
	if h != want {
		t.Fatalf("%+v, want %+v", h, want)
	}
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestABoxHostRefusalNamesTheBoxAndTheCommandsThatAllowIt(t *testing.T) {
	host := domain.HostPort{Host: "google.com", Port: 80}
	head := "moor refused GET http://google.com/\n" +
		"host google.com:80: no task, repository or org rule allows GET / on it\n" +
		"Narrowest line: permissions.hosts: [google.com:80]\n"
	got := domain.BoxHostRefusal("dev", "https://moor.example/", "GET", "http://google.com/", host, "/")
	want := head + "This Box's lines do not allow it. To allow it: moor box blocked dev, then moor box allow dev <id>, or open https://moor.example/boxes/dev (Refused requests).\n"
	if got != want {
		t.Errorf("with a portal:\n%s\nwant:\n%s", got, want)
	}
	got = domain.BoxHostRefusal("dev", "", "GET", "http://google.com/", host, "/")
	want = head + "This Box's lines do not allow it. To allow it: moor box blocked dev, then moor box allow dev <id>.\n"
	if got != want {
		t.Errorf("without a portal:\n%s\nwant:\n%s", got, want)
	}
	if got := domain.HostRefusal("task/7", "GET", "http://google.com/", host, "/"); strings.Contains(got, "moor box") {
		t.Errorf("a task's refusal names a Box command:\n%s", got)
	}
}
