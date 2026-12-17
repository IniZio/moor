package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestParseHostPort(t *testing.T) {
	ok := map[string]domain.HostPort{
		"registry.npmjs.org":          {Host: "registry.npmjs.org", Port: 443},
		"*.Staging.shop.example:5432": {Host: "*.staging.shop.example", Port: 5432},
		"localhost:1":                 {Host: "localhost", Port: 1},
		"10.0.0.1:65535":              {Host: "10.0.0.1", Port: 65535},
	}
	for in, want := range ok {
		got, err := domain.ParseHostPort(in)
		if err != nil || got != want {
			t.Errorf("%q: got %+v, %v, want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", ":443", "example.com:", "example.com:0", "example.com:65536", "example.com:http", "*:443", "*.", "a*.example.com", "https://example.com", "example.com/path"} {
		if _, err := domain.ParseHostPort(in); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%q: err = %v", in, err)
		}
	}
	if s := (domain.HostPort{Host: "a.example", Port: 443}).String(); s != "a.example" {
		t.Errorf("the default port prints as %q", s)
	}
}

func TestParseEntry(t *testing.T) {
	ok := map[string]domain.Entry{
		"GET /**":                                {Methods: []domain.Method{"GET"}, Path: "/**"},
		"GET|POST /repos/{repo}/pulls":           {Methods: []domain.Method{"GET", "POST"}, Path: "/repos/{repo}/pulls"},
		"DELETE /repos/{repo}/issues/*/labels/*": {Methods: []domain.Method{"DELETE"}, Path: "/repos/{repo}/issues/*/labels/*"},
		"GET /{repo}.git/info/refs":              {Methods: []domain.Method{"GET"}, Path: "/{repo}.git/info/refs"},
		"POST /{allowed}.git/git-upload-pack":    {Methods: []domain.Method{"POST"}, Path: "/{allowed}.git/git-upload-pack"},
	}
	for in, want := range ok {
		got, err := domain.ParseEntry(in)
		if err != nil || !reflect.DeepEqual(got, want) || got.String() != in {
			t.Errorf("%q: got %+v, %v, want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "GET", "/x", "get /x", "GET|GET /x", "FETCH /x", "GET x", "GET /x?y=1", "GET /a b", "GET /a**", "GET /{owner}/x",
		"GET /[ab]", "GET /../x", "GET /a/./b", "GET| /x", "* /x",
	} {
		if _, err := domain.ParseEntry(in); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%q: err = %v", in, err)
		}
	}
}

func TestAnEntryWithNoPathNamesItsProblemApartFromItsHint(t *testing.T) {
	for in, problem := range map[string]string{"PATCH": "PATCH names no path", "GET /a b": "GET /a b has a space in its path"} {
		_, err := domain.ParseEntry(in)
		var h *domain.HintedError
		if !errors.As(err, &h) || !errors.Is(err, domain.ErrBadSettings) {
			t.Fatalf("%q: err = %v, want a HintedError that is a bad settings", in, err)
		}
		if h.Problem != problem || !strings.Contains(h.Hint, "METHODS /path") || strings.Contains(h.Problem, "METHODS") {
			t.Errorf("%q: problem %q, hint %q", in, h.Problem, h.Hint)
		}
	}
}

func TestValidateRefusesWhatTheParserWouldNot(t *testing.T) {
	app := domain.Credential{Name: "github", App: &domain.GitHubApp{AppID: 1}}
	good := domain.Rule{
		Name: "gh", Hosts: []domain.HostPort{{Host: "api.github.com", Port: 443}}, Credential: "github",
		Inject: domain.HeaderInject{Name: "Authorization", Form: "token {secret}"}, Allow: domain.Access{Any: true},
	}
	if err := (domain.Settings{Credentials: []domain.Credential{app}, Rules: []domain.Rule{good}}).Validate(); err != nil {
		t.Fatalf("a whole document: %v", err)
	}
	noCred, noInject, noAllow := good, good, good
	staticReads, envReads := good, good
	noApp := domain.Credential{Name: "github", App: &domain.GitHubApp{}}
	staticReads.Allow = domain.Access{Entries: []domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/{allowed}.git/info/refs"}}}
	envReads.BoxEnv = []domain.EnvVar{{Name: "R", Value: "{allowed}"}}
	noCred.Credential = "Not A Name"
	noInject.Inject = nil
	noAllow.Allow = domain.Access{}
	for name, s := range map[string]domain.Settings{
		"a credential that is no name": {Credentials: []domain.Credential{app}, Rules: []domain.Rule{noCred}},
		"a credential, no inject":      {Credentials: []domain.Credential{app}, Rules: []domain.Rule{noInject}},
		"no allow":                     {Credentials: []domain.Credential{app}, Rules: []domain.Rule{noAllow}},
		"an App with no app_id":        {Credentials: []domain.Credential{noApp}},
		"a repeated rule":              {Credentials: []domain.Credential{app}, Rules: []domain.Rule{good, good}},
		"{allowed} with a value":       {Rules: []domain.Rule{staticReads}},
		"{allowed} in box_env":         {Credentials: []domain.Credential{app}, Rules: []domain.Rule{envReads}},
	} {
		if err := s.Validate(); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSecretKeysAreTheAppFieldsAndTheValueOfEachOtherCredentialARuleNames(t *testing.T) {
	rule := func(name, cred string) domain.Rule {
		return domain.Rule{Name: name, Credential: cred, Inject: domain.HeaderInject{Name: "x", Form: "{secret}"}}
	}
	s := domain.Settings{
		Credentials: []domain.Credential{{Name: "github", App: &domain.GitHubApp{AppID: 1}}},
		Rules:       []domain.Rule{rule("gh", "github"), rule("model", "anthropic"), rule("model2", "anthropic"), {Name: "npm"}},
	}
	want := []domain.NamedSecret{{Key: "github/private_key", Needed: true}, {Key: "github/webhook_secret"}, {Key: "anthropic/value", Needed: true}}
	if got := s.SecretKeys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if !s.CredentialSet("github", []string{"github/private_key"}) || s.CredentialSet("github", []string{"github/webhook_secret"}) {
		t.Error("a GitHub App is set by its private key alone")
	}
	if !s.CredentialSet("anthropic", []string{"anthropic/value"}) || s.CredentialSet("anthropic", nil) {
		t.Error("another credential is set by its stored value")
	}
}
