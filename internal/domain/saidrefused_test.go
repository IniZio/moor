package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A writer moor takes no request from reads the sentence and why, and a step only where the email is what is wrong and the
// deployment's sign-in can mend it. No note says which emails moor has.
func TestSaidRefusedNoteGivesAStepOnlyToAnEmailNoMoorPersonHas(t *testing.T) {
	t.Parallel()
	const head = domain.SaidNotMember + " Your request came from "
	for _, c := range []struct {
		name, why, portal string
		byEmail           bool
		want              string
	}{
		{"a guest", "a guest account", "https://moor.test", true, head + "a guest account."},
		{"a guest where nobody signs in by email", "a guest account", "https://moor.test", false, head + "a guest account."},
		{"unknown email, email sign-in", domain.RefusedNoPerson, "https://moor.test", true, head + "an email no moor person has. Sign in to moor at <https://moor.test> with the email of your Slack account, then mention moor again."},
		{"unknown email, no portal address", domain.RefusedNoPerson, "", true, head + "an email no moor person has. Sign in to moor with the email of your Slack account, then mention moor again."},
		{"unknown email, other sign-in", domain.RefusedNoPerson, "https://moor.test", false, head + "an email no moor person has. This moor does not sign people in by email, so it cannot match your Slack account to a person."},
	} {
		if got := domain.SaidRefusedNote(c.why, c.portal, c.byEmail); got != c.want {
			t.Errorf("%s: told %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAppInstallURLNamesTheAppsInstallPageAndIsEmptyWithNoSlug(t *testing.T) {
	t.Parallel()
	if got := domain.AppInstallURL("moor-app"); got != "https://github.com/apps/moor-app/installations/new" {
		t.Errorf("url %q", got)
	}
	if got := domain.AppInstallURL(""); got != "" {
		t.Errorf("url %q, want none with no slug", got)
	}
}
