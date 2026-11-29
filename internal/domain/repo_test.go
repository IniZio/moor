package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestParseRepoLink(t *testing.T) {
	want := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for _, in := range []string{
		"example-org/shop-web", "github.com/example-org/shop-web",
		"https://github.com/example-org/shop-web", "http://github.com/example-org/shop-web", "HTTPS://GitHub.com/Example-Org/Shop-Web",
		"https://github.com/example-org/shop-web/", "https://github.com/example-org/shop-web.git", "https://github.com/example-org/shop-web.git/",
		"  https://github.com/example-org/shop-web\n", "https://github.com/example-org/shop-web?tab=readme#top",
		"https://github.com/example-org/shop-web/pull/91", "https://github.com/example-org/shop-web/pull/91/", "http://github.com/example-org/shop-web/pull/91",
	} {
		got, err := domain.ParseRepoLink(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v", in, got, err)
		}
	}
	if got, err := domain.ParseRepoLink("https://forge.example/group/sub/project.git"); err != nil || got != (domain.Repo{Host: "forge.example", Path: "group/sub/project"}) {
		t.Errorf("another host: got %v, %v", got, err)
	}
	for _, in := range []string{
		"", "https://", "https://github.com", "https://github.com/example-org", "https://github.com/example-org/shop-web/issues/9",
		"https://github.com/example-org/shop-web/pull/x", "https://github.com/example-org/shop-web/pull", "ftp://github.com/example-org/shop-web",
		"javascript:alert(1)", "not a repository", "https://github.com/a b/c",
	} {
		if _, err := domain.ParseRepoLink(in); !errors.Is(err, domain.ErrBadRepo) {
			t.Errorf("%q: err = %v", in, err)
		}
	}
}

func TestParseRepo(t *testing.T) {
	ok := map[string]domain.Repo{
		"example-org/shop-web":            {Host: "github.com", Path: "example-org/shop-web"},
		"Example-Org/Shop-Web":            {Host: "github.com", Path: "example-org/shop-web"},
		"my.org/repo":                     {Host: "github.com", Path: "my.org/repo"},
		"forge.example/example-org/shop":  {Host: "forge.example", Path: "example-org/shop"},
		"Forge.Example/group/sub/project": {Host: "forge.example", Path: "group/sub/project"},
		"localhost/example-org/shop":      {Host: "localhost", Path: "example-org/shop"},
		"forge.example/a":                 {Host: "github.com", Path: "forge.example/a"},
	}
	for in, want := range ok {
		got, err := domain.ParseRepo(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "shop", "/shop", "a/", "a//b", "a/b/", "a b/c", " a/b", "a/b ", "a/..", "./b",
		"a/b/c", "github/a/b", "forge.example/", "a/b?x", "a/b\n",
	} {
		if _, err := domain.ParseRepo(in); !errors.Is(err, domain.ErrBadRepo) {
			t.Errorf("%q: err = %v", in, err)
		}
	}
}
