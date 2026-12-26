package yamlfile_test

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestParseRepoSpecTakesTheKeysTheDomainLists(t *testing.T) {
	_, err := yamlfile.ParseRepoSpec([]byte("zz_probe: 1\n"))
	m := regexp.MustCompile(`which has ([a-z_]+(?:, [a-z_]+)*)`).FindStringSubmatch(fmt.Sprint(err))
	if m == nil {
		t.Fatalf("the parser did not name its keys: %v", err)
	}
	var want []string
	for _, k := range domain.RepoSpecKeys() {
		want = append(want, k.Name)
	}
	if got := strings.Split(m[1], ", "); !slices.Equal(got, want) {
		t.Errorf("the parser takes %v, the domain lists %v", got, want)
	}
}

func TestParseRepoSpecExampleCarriesEveryKey(t *testing.T) {
	b, err := os.ReadFile("testdata/example-repo-spec.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := yamlfile.ParseRepoSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	wantHosts := []domain.HostAllow{
		{Host: domain.HostPort{Host: "download.redis.io", Port: 443}, Allow: domain.DefaultHostAllow()},
		{Host: domain.HostPort{Host: "www.freshup.com.hk", Port: 443}, Allow: domain.DefaultHostAllow()},
		{Host: domain.HostPort{Host: "storage.googleapis.com", Port: 443}, Allow: []domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/flutter_infra_release/**"}}},
	}
	if !reflect.DeepEqual(s.Hosts, wantHosts) {
		t.Errorf("hosts %+v, want %+v", s.Hosts, wantHosts)
	}
	wantEtc := []domain.EtcHost{{Name: "api.smart-fridge.local", Addr: "box"}, {Name: "auth.smart-fridge.local", Addr: "10.0.0.7"}}
	if !reflect.DeepEqual(s.EtcHosts, wantEtc) {
		t.Errorf("etc_hosts %+v, want %+v", s.EtcHosts, wantEtc)
	}
	if s.Setup != "make setup && docker compose pull" {
		t.Errorf("setup %q", s.Setup)
	}
	if want := []domain.Repo{{Host: "github.com", Path: "oursky/freshup-shared"}}; !reflect.DeepEqual(s.Read, want) {
		t.Errorf("read %+v, want %+v", s.Read, want)
	}
	wantPrompts := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest}}}
	if !reflect.DeepEqual(s.Prompts.Forge, wantPrompts) {
		t.Errorf("prompts forge %+v, want %+v", s.Prompts.Forge, wantPrompts)
	}
	if len(s.Secrets) != 2 {
		t.Fatalf("secrets %+v", s.Secrets)
	}
	want := domain.Rule{
		Name: "airwallex-sandbox", Credential: "airwallex-sandbox", Hosts: []domain.HostPort{{Host: "api-demo.airwallex.com", Port: 443}},
		Inject: domain.HeaderInject{Name: "Authorization", Form: "Bearer {secret}"},
		Allow:  domain.Access{Entries: []domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/**"}, {Methods: []domain.Method{"POST"}, Path: "/api/v1/**"}}},
		BoxEnv: []domain.EnvVar{{Name: "AIRWALLEX_API_KEY", Value: domain.PlaceholderText}},
	}
	if !reflect.DeepEqual(s.Secrets[0], want) {
		t.Errorf("secret %+v, want %+v", s.Secrets[0], want)
	}
	if s.Secrets[1].Inject != (domain.BasicInject{User: "oursky+smartfridge"}) {
		t.Errorf("quay %+v", s.Secrets[1])
	}
}

func TestAnEmptyRepoSpecIsValidAndChangesNothing(t *testing.T) {
	for _, text := range []string{"", "\n", "# only a comment\n", "{}\n", "~\n"} {
		s, err := yamlfile.ParseRepoSpec([]byte(text))
		if err != nil || !reflect.DeepEqual(s, domain.RepoSpec{}) {
			t.Errorf("%q: %+v, %v", text, s, err)
		}
	}
}

func TestParseRepoSpecEachKeyAlone(t *testing.T) {
	cases := map[string]func(domain.RepoSpec) bool{
		"hosts: [a.example.com]":                       func(s domain.RepoSpec) bool { return len(s.Hosts) == 1 },
		"hosts:\n  - a.example.com:8443: [\"GET /x\"]": func(s domain.RepoSpec) bool { return s.Hosts[0].Host.Port == 8443 },
		"etc_hosts: {db.local: 127.0.0.1}":             func(s domain.RepoSpec) bool { return s.EtcHosts[0].Addr == "127.0.0.1" },
		"setup: make setup":                            func(s domain.RepoSpec) bool { return s.Setup == "make setup" },
		"read: [github.com/owner/name]":                func(s domain.RepoSpec) bool { return s.Read[0].String() == "github.com/owner/name" },
	}
	for text, ok := range cases {
		s, err := yamlfile.ParseRepoSpec([]byte(text))
		if err != nil || !ok(s) {
			t.Errorf("%q: %+v, %v", text, s, err)
		}
	}
}

func TestParseRepoSpecRefusesWhatItCannotRead(t *testing.T) {
	secret := "secrets:\n  s:\n    hosts: [a.example.com]\n    send: {basic_user: u}\n    allow: ['GET /**']\n"
	cases := []struct{ name, text, want string }{
		{"unknown key", "services: {}\n", "unknown key \"services\""},
		{"sops file secret", "files: {}\n", "unknown key \"files\""},
		{"repeated key", "setup: a\nsetup: b\n", "repeated"},
		{"hosts not a list", "hosts: a.example.com\n", "must be a list"},
		{"bad host", "hosts: [\"not a host\"]\n", "host"},
		{"host twice", "hosts: [a.example.com, a.example.com]\n", "listed twice"},
		{"bad entry", "hosts:\n  - a.example.com: [\"FETCH /x\"]\n", "method"},
		{"host map with two keys", "hosts:\n  - {a.example.com: [\"GET /\"], b.example.com: [\"GET /\"]}\n", "one host"},
		{"etc_hosts bad address", "etc_hosts: {db.local: nowhere}\n", "IP address or box"},
		{"etc_hosts bad name", "etc_hosts: {'*.local': box}\n", "name"},
		{"setup two lines", "setup: |\n  a\n  b\n", "one line"},
		{"setup not text", "setup: 3\n", "must be text"},
		{"read owner and name only", "read: [owner/name]\n", "host/owner/name"},
		{"read host only", "read: [github.com]\n", "host/owner/name"},
		{"read two segments of no host", "read: [a/b/c]\n", "host/owner/name"},
		{"the secret key of a stored spec", strings.Replace(secret, "    send:", "    secret: stored\n    send:", 1), yamlfile.SecretRefusal},
		{"secret without hosts", strings.Replace(secret, "    hosts: [a.example.com]\n", "", 1), "hosts"},
		{"secret unknown key", secret + "    credential: x\n", "unknown key \"credential\""},
		{"secret bad name", strings.Replace(secret, "  s:", "  Bad Name:", 1), "name"},
		{"two documents", "setup: a\n---\nsetup: b\n", "second YAML document"},
	}
	for _, c := range cases {
		_, err := yamlfile.ParseRepoSpec([]byte(c.text))
		if !errors.Is(err, yamlfile.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error holding %q", c.name, err, c.want)
		}
	}
}

func TestParseRepoSpecNamesTheLineOfEachProblem(t *testing.T) {
	_, err := yamlfile.ParseRepoSpec([]byte("setup: ok\netc_hosts:\n  a.local: box\n  b.local: nowhere\nread: [x]\n"))
	var errs yamlfile.ParseErrors
	if !errors.As(err, &errs) || len(errs) != 2 || errs[0].Line != 4 || errs[1].Line != 5 {
		t.Fatalf("%v", err)
	}
}

func TestACommentOverAStoredSecretKeyIsKept(t *testing.T) {
	in := "secrets:\n  quay:\n    hosts: [quay.io]\n    # Sealed in the portal.\n    secret: stored\n    send: {basic_user: u}\n    allow: [\"GET /**\"]\n"
	_, out, err := yamlfile.ReadRepoSpec([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(out); !strings.Contains(text, "# Sealed in the portal.") || strings.Contains(text, "secret: stored") {
		t.Errorf("read back:\n%s", text)
	}
}
