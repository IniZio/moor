package proxy

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestARuleIsListedOnlyWhenItsJSONSaysSo(t *testing.T) {
	for body, want := range map[string]bool{
		`{"name":"linear","hosts":["api.linear.app"],"allow":["*"],"graphql_listed":true}`: true,
		`{"name":"linear","hosts":["api.linear.app"],"allow":["*"]}`:                       false,
	} {
		var w wire.PolicyRule
		if err := json.Unmarshal([]byte(body), &w); err != nil {
			t.Fatal(err)
		}
		r, err := ruleOf(w)
		if err != nil {
			t.Fatal(err)
		}
		if r.GraphQLListed != want {
			t.Errorf("%s: listed %v, want %v", body, r.GraphQLListed, want)
		}
	}
}
