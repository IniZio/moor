package domain

import "testing"

// What the agent is typed for a line written outside moor names where it was written only when it has an address: a
// line with none reads "Kai on Slack wrote;", never "wrote at ;". The one function serves GitHub and Slack alike.
func TestALineFromOutsideNamesItsAddressOnlyWhenItHasOne(t *testing.T) {
	t.Parallel()
	const answer = "; answer with the reply tool:\n\n"
	for name, c := range map[string]struct {
		data MessageData
		want string
	}{
		"slack with an address":  {MessageData{Text: "fix it", Origin: &Origin{Surface: SurfaceSlack, Account: "Kai", URL: "https://acme.slack.com/archives/C1/p1"}}, "Kai on Slack wrote at https://acme.slack.com/archives/C1/p1" + answer + "fix it"},
		"github with an address": {MessageData{Text: "fix it", Origin: &Origin{Surface: "GitHub", Account: "kai", URL: "https://github.com/o/r/pull/9#c1"}}, "kai on GitHub wrote at https://github.com/o/r/pull/9#c1" + answer + "fix it"},
		"slack with none":        {MessageData{Text: "fix it", Origin: &Origin{Surface: SurfaceSlack, Account: "Kai"}}, "Kai on Slack wrote" + answer + "fix it"},
		"github with none":       {MessageData{Text: "fix it", Origin: &Origin{Surface: "GitHub", Account: "kai"}}, "kai on GitHub wrote" + answer + "fix it"},
		"typed in moor":          {MessageData{Text: "fix it"}, "fix it"},
	} {
		if got := c.data.Line(); got != c.want {
			t.Errorf("%s: Line = %q, want %q", name, got, c.want)
		}
		if got := PromptText(c.data.Line()); got != "fix it" {
			t.Errorf("%s: PromptText = %q, want the text alone", name, got)
		}
	}
}
