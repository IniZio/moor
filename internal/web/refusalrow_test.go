package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// TestARefusalNoPersonCanAllowKeepsItsRowText pins what each row of a request with no Allow says. A reason added
// to the domain with no row here fails it.
// A refused node's row says what the node's own refusal says, not the step of every other GraphQL refusal.
func TestARefusedNodeRowSaysOnlyTheNodesAdvice(t *testing.T) {
	for _, detail := range []string{domain.NodeOffRepos, domain.NodeUnreadable, domain.NodeUnasked} {
		advice, _ := domain.GraphQLAdvice(detail)
		got := notAllowable(domain.BlockedRequest{Proxy: domain.BoxProxy, Reason: domain.DenyGraphQL, Detail: detail}, false)
		if got != advice || strings.Contains(got, "graphql_mutations") {
			t.Errorf("row for %q says %q, want %q", detail, got, advice)
		}
	}
}

func TestARefusalNoPersonCanAllowKeepsItsRowText(t *testing.T) {
	want := map[domain.DenyReason]string{
		domain.DenyHost:       "Needs a rule in settings",
		domain.DenyRequest:    "Needs a rule in settings",
		domain.DenyAsk:        "Needs a rule in settings",
		domain.DenyGraphQL:    "Edit graphql_mutations in settings",
		domain.DenyMerge:      "Merging is never allowed",
		domain.DenyPush:       "",
		domain.DenyProtected:  "A protected branch takes no push from a task: edit protected_branches in settings",
		domain.DenyShadow:     "A Try only reads GitHub",
		domain.DenyShadowSlow: "A push to the Try's copy of GitHub ends after 2 minutes",
		domain.DenyForge:      "Give GitHub read access in the saved task, or pick it on a new task",
		domain.DenyPullOwn:    "A task changes only pull requests moor opened",
	}
	for _, reason := range domain.DenyReasons() {
		text, ok := want[reason]
		if !ok {
			t.Errorf("reason %q has no row here: say what its row text is", reason)
			continue
		}
		if got := notAllowable(domain.BlockedRequest{Proxy: domain.DeskProxy, Reason: reason}, false); got != text {
			t.Errorf("%s: row text %q, want %q", reason, got, text)
		}
	}
}
