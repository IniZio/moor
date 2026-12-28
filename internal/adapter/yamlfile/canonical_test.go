package yamlfile_test

import (
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
)

// A key written in another style, with its comments, anchors and free order moved, has the value it had; an item added
// to a set, or a list moor reads in order reordered, does not.
func TestAKeysValueIsTheSameWhateverFormItIsWrittenIn(t *testing.T) {
	t.Parallel()
	block := "hosts:\n  - a.example.com\n  - b.example.com\nsecrets:\n  deploy:\n    # the deploy key\n    hosts:\n      - api.example.com\n      - cdn.example.com\n    send:\n      basic_user: ci\n    allow:\n      - GET /v1/**\nread:\n  - github.com/o/a\n  - github.com/o/b\nslack:\n  channel: \"#shop\"\n  default: true\n"
	same := "slack: {default: true, channel: '#shop'}\nread: [github.com/o/b, github.com/o/a]\nsecrets: {deploy: {allow: [\"GET /v1/**\"], send: {basic_user: \"ci\"}, hosts: [cdn.example.com, api.example.com]}}\nhosts: [a.example.com, b.example.com]\n"
	moved := "hosts: [b.example.com, a.example.com]\nsecrets: {deploy: {hosts: [api.example.com, cdn.example.com, evil.test], send: {basic_user: ci}, allow: [\"GET /v1/**\"]}}\nread: [github.com/o/a, github.com/o/b]\nslack: {channel: \"#shop\", default: true}\n"
	was := values(t, block)
	for k, v := range values(t, same) {
		if was[k] != v {
			t.Errorf("%s: %q, want %q", k, v, was[k])
		}
	}
	now := values(t, moved)
	for k, want := range map[string]bool{"hosts": true, "secrets": true, "read": false, "slack": false} {
		if got := now[k] != was[k]; got != want {
			t.Errorf("%s changed %v, want %v: %q over %q", k, got, want, now[k], was[k])
		}
	}
	t.Logf("secrets as written the one way:\n%s", was["secrets"])
}

func values(t *testing.T, text string) map[string]string {
	t.Helper()
	got, err := yamlfile.RepoSpecValues([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return got
}
