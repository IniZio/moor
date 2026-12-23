package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheWirePolicyCarriesWhetherARuleListsItsGraphQLMutations(t *testing.T) {
	host, _ := domain.ParseHostPort("api.linear.app")
	rule := func(name string, listed bool) domain.Rule {
		return domain.Rule{Name: name, Hosts: []domain.HostPort{host}, Allow: domain.Access{Any: true}, GraphQLListed: listed}
	}
	w := policyOf(domain.Policy{Rules: []domain.Rule{rule("listed", true), rule("open", false)}})
	if !w.Rules[0].GraphQLListed || w.Rules[1].GraphQLListed {
		t.Fatalf("listed %v %v", w.Rules[0].GraphQLListed, w.Rules[1].GraphQLListed)
	}
	listed, _ := json.Marshal(w.Rules[0])
	open, _ := json.Marshal(w.Rules[1])
	if !strings.Contains(string(listed), `"graphql_listed":true`) || strings.Contains(string(open), "graphql_listed") {
		t.Fatalf("json %s and %s", listed, open)
	}
}
