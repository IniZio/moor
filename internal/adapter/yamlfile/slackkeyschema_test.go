package yamlfile

import (
	"encoding/json"
	"strings"
	"testing"
)

// The schema takes the slack key as the channel alone or as a mapping of channel and default, and refuses what the
// parser refuses, so the editor and the parser agree.
func TestTheRepoSpecSchemaTakesBothFormsOfTheSlackKey(t *testing.T) {
	schema := compile(t, RepoSpecSchema())
	for text, ok := range map[string]bool{
		"slack: \"#dev\"\n":                              true,
		"slack: {channel: \"#dev\", default: true}\n":    true,
		"slack: {channel: \"#dev\"}\n":                   true,
		"slack: {channel: \"#dev\", primary: true}\n":    false,
		"slack: {default: true}\n":                       false,
		"slack: {channel: \"#dev\", default: \"yes\"}\n": false,
		"slack: [\"#dev\"]\n":                            false,
	} {
		if err := validates(t, schema, text); (err == nil) != ok {
			t.Errorf("%q: schema error %v, want accepted %v", text, err, ok)
		}
	}
}

// The schema an editor shows for the slack key says a prompt starts a task there, as well as that saved tasks notify there,
// and that leaving it out does neither.
func TestTheRepoSpecSchemaSaysTheSlackKeyStartsTasksAsWellAsNotifies(t *testing.T) {
	raw, err := json.Marshal(RepoSpecSchema())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	got := doc.Properties["slack"].Description
	for _, want := range []string{"starts a task on this repository", "notify: [slack]", "start nothing from Slack and post nothing"} {
		if !strings.Contains(got, want) {
			t.Errorf("the slack key's description is %q, want %q in it", got, want)
		}
	}
}
