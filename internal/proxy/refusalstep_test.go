package proxy_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

const (
	allowIt    = "A person may allow it"
	allowLine  = "The task does not wait for this. A person may allow it on the task's page, and a later attempt then passes."
	graphqlEnd = "Edit graphql_mutations in settings."
)

func lastLine(body string) string {
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	return lines[len(lines)-1]
}

func TestTheRefusalOfAMutationOffTheRulesListEndsWithTheStepThePageShows(t *testing.T) {
	g := newGraphQLRig(t, githubRule(false), linearRule(true, "mergeIssues"))
	code, got, _ := g.sendPath(t, http.MethodPost, linearHost, "/graphql", gqlBody(t, issueCreate))
	if code != http.StatusForbidden || lastLine(got) != graphqlEnd || strings.Contains(got, allowIt) {
		t.Errorf("%d %q, want a 403 ending %q with no offer to allow it", code, got, graphqlEnd)
	}
}

// refusalEnds is how the 403 of each reason ends with no advice: the offer to allow it, the sentence of the table
// of next steps, or nothing past the first line. A reason added to the domain with no row here fails the test.
var refusalEnds = map[domain.DenyReason]string{
	domain.DenyHost:       allowLine,
	domain.DenyRequest:    allowLine,
	domain.DenyAsk:        allowLine,
	domain.DenyGraphQL:    graphqlEnd,
	domain.DenyMerge:      "Merging is never allowed.",
	domain.DenyPush:       "",
	domain.DenyProtected:  "A protected branch takes no push from a task: edit protected_branches in settings.",
	domain.DenyShadow:     "A Try only reads GitHub.",
	domain.DenyShadowSlow: "A push to the Try's copy of GitHub ends after 2 minutes.",
	domain.DenyForge:      "Give GitHub read access in the saved task, or pick it on a new task.",
	domain.DenyPullOwn:    "A task changes only pull requests moor opened.",
}

func TestTheRefusalOfEachReasonEndsWithTheOfferToAllowItOnlyWhereThePageShowsAllow(t *testing.T) {
	for _, reason := range domain.DenyReasons() {
		want, ok := refusalEnds[reason]
		if !ok {
			t.Errorf("reason %q has no row in refusalEnds: say how its 403 ends", reason)
			continue
		}
		code, body := proxy.Refusal(reason, "GET /css", "")
		allowable := domain.BlockedRequest{Proxy: domain.BoxProxy, Entry: "GET /css", Reason: reason}.Allowable()
		if got := strings.Contains(body, allowIt); code != http.StatusForbidden || got != allowable {
			t.Errorf("%s: %d, offers to allow it %v, the page shows Allow %v: %q", reason, code, got, allowable, body)
		}
		if got := bodyAfterFirstLine(body); got != want {
			t.Errorf("%s: the body goes on with %q, want %q", reason, got, want)
		}
	}
}

// bodyAfterFirstLine is what the 403 says after the line that names the refusal, empty when it says no more.
func bodyAfterFirstLine(body string) string {
	_, rest, _ := strings.Cut(strings.TrimSuffix(body, "\n"), "\n")
	return rest
}

func TestARefusalWithAdviceEndsWithTheAdviceAlone(t *testing.T) {
	_, body := proxy.Refusal(domain.DenyRequest, "GET /css", "Fetch it from the saved task's repository")
	if lastLine(body) != "Fetch it from the saved task's repository" || strings.Contains(body, allowIt) {
		t.Errorf("%q", body)
	}
}

func TestARefusalWithNoEntryOffersNoAllow(t *testing.T) {
	for _, reason := range []domain.DenyReason{domain.DenyHost, domain.DenyRequest, domain.DenyAsk} {
		_, body := proxy.Refusal(reason, "", "")
		if strings.Contains(body, allowIt) || bodyAfterFirstLine(body) != "" {
			t.Errorf("%s: %q", reason, body)
		}
	}
}
