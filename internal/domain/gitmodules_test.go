package domain_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// manyModules is a .gitmodules file of n submodules, with the repositories it names in order of first appearance:
// every fifth entry names the repository of entry i/2 in another form, often again, and every seventh names another host.
func manyModules(n int) (file []byte, want []domain.Repo) {
	var b strings.Builder
	named := map[int]bool{}
	repo := func(k int) {
		if !named[k] {
			named[k] = true
			want = append(want, domain.Repo{Host: "github.com", Path: domain.RepoPath(fmt.Sprintf("example-org/lib-%d", k))})
		}
	}
	b.WriteString("[core]\n\turl = https://github.com/example-org/not-a-module\n")
	for i := range n {
		fmt.Fprintf(&b, "[submodule \"m%d\"]\n\tpath = m%d\n", i, i)
		switch {
		case i%7 == 6:
			fmt.Fprintf(&b, "\turl = https://gitlab.com/example-org/far-%d.git\n", i)
		case i%5 == 4:
			fmt.Fprintf(&b, "  URL=   \"git@github.com:Example-Org/Lib-%d.git\"  \n", i/2)
			repo(i / 2)
		case i%3 == 0:
			fmt.Fprintf(&b, "\turl = ../lib-%d.git\n", i)
			repo(i)
		default:
			fmt.Fprintf(&b, "\turl = https://github.com/Example-Org/LIB-%d\n", i)
			repo(i)
		}
	}
	return []byte(b.String()), want
}

func TestAGitModulesFileOfThousandsNamesEachRepositoryOnceInTheOrderItFirstAppears(t *testing.T) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	file, want := manyModules(3000)
	if got := domain.GitModuleRepos(file, own); !reflect.DeepEqual(got, want) {
		t.Errorf("got %d repositories, want %d", len(got), len(want))
	}
}

func BenchmarkGitModuleRepos(b *testing.B) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for _, n := range []int{1000, 10000, 27000} {
		file, _ := manyModules(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				domain.GitModuleRepos(file, own)
			}
		})
	}
}

// BenchmarkLeftOutPolicy is the part of a first start that runs with no network: the read set of a repository whose
// submodules are all left out, its Box proxy policy, and that policy as JSON.
func BenchmarkLeftOutPolicy(b *testing.B) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	for _, n := range []int{1000, 10000, 27000} {
		file, _ := manyModules(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				s := domain.NewReadSet(own, nil, nil)
				s.LeftOut = domain.GitModuleRepos(file, own)
				if _, err := json.Marshal(domain.Settings{}.PolicyFor(domain.BoxProxy, 1, domain.Rule{}, s, nil)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
