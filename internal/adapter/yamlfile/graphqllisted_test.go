package yamlfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func linearRule(t *testing.T, lines ...string) domain.Rule {
	t.Helper()
	text := "rules:\n  linear:\n    hosts: [api.linear.app]\n    allow: [\"POST /graphql\"]\n" + strings.Join(lines, "\n") + "\n"
	doc, err := yamlfile.ParseSettings([]byte(text))
	if err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	return doc.Settings().Rules[0]
}

func TestARuleIsListedWhenItHasTheGraphQLMutationsKeyAlsoWhenItIsEmpty(t *testing.T) {
	cases := map[string]struct {
		line   string
		listed bool
		names  []string
	}{
		"no key":     {"", false, nil},
		"empty list": {"    graphql_mutations: []", true, nil},
		"one name":   {"    graphql_mutations: [issueCreate]", true, []string{"issueCreate"}},
	}
	for name, c := range cases {
		r := linearRule(t, c.line)
		if r.GraphQLListed != c.listed || len(r.GraphQLMutations) != len(c.names) || (c.names != nil && !reflect.DeepEqual(r.GraphQLMutations, c.names)) {
			t.Errorf("%s: listed %v names %#v, want listed %v names %#v", name, r.GraphQLListed, r.GraphQLMutations, c.listed, c.names)
		}
	}
}

func TestAListedRuleWithNoNamesRendersAnEmptyListAndReadsBackListed(t *testing.T) {
	out := renderLinear(t, domain.Rule{GraphQLListed: true})
	if !strings.Contains(out, "graphql_mutations: []") {
		t.Fatalf("no empty list:\n%s", out)
	}
	if r := reparse(t, out); !r.GraphQLListed || len(r.GraphQLMutations) != 0 {
		t.Fatalf("read back listed %v names %#v:\n%s", r.GraphQLListed, r.GraphQLMutations, out)
	}
}

func TestARuleRendersTheGraphQLMutationsKeyOnlyWhenListed(t *testing.T) {
	for name, r := range map[string]domain.Rule{
		"listed, a name": {GraphQLListed: true, GraphQLMutations: []string{"issueCreate"}},
		"not listed":     {},
	} {
		out := renderLinear(t, r)
		if has := strings.Contains(out, "graphql_mutations:"); has != r.GraphQLListed {
			t.Errorf("%s: graphql_mutations written %v:\n%s", name, has, out)
		}
		if got := reparse(t, out); got.GraphQLListed != r.GraphQLListed || !reflect.DeepEqual(got.GraphQLMutations, r.GraphQLMutations) {
			t.Errorf("%s: read back listed %v names %#v:\n%s", name, got.GraphQLListed, got.GraphQLMutations, out)
		}
	}
}

func renderLinear(t *testing.T, r domain.Rule) string {
	t.Helper()
	host, _ := domain.ParseHostPort("api.linear.app")
	r.Name, r.Hosts, r.Allow = "linear", []domain.HostPort{host}, domain.Access{Any: true}
	out, err := yamlfile.RenderSettings(domain.Settings{Rules: []domain.Rule{r}})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func reparse(t *testing.T, out string) domain.Rule {
	t.Helper()
	doc, err := yamlfile.ParseSettings([]byte(out))
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	return doc.Settings().Rules[0]
}
