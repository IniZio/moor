package wire

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The copies of a policy are read by a proxy that another release builds, so their field names are this contract's.
func TestAPolicyCarriesItsCopiesUnderTheNamesTheSpecGives(t *testing.T) {
	const copies = `[
  {"repo": {"host": "github.com", "path": "acme/shop"}, "ref": "refs/pull/129/head", "commit": "4f0c2d1", "pull_requests": "write"},
  {"repo": {"host": "github.com", "path": "acme/home"}, "ref": "", "commit": "9a1b7e3", "pull_requests": ""}
]`
	var list []PolicyCopy
	if err := json.Unmarshal([]byte(copies), &list); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(Policy{Copies: list})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Copies   json.RawMessage `json:"copies"`
		ReadOnly *bool           `json:"read_only"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	var want, have any
	if err := json.Unmarshal([]byte(copies), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got.Copies, &have); err != nil {
		t.Fatalf("no copies in %s", b)
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("copies %s, want %s", got.Copies, copies)
	}
	if got.ReadOnly != nil {
		t.Errorf("read_only is sent though the policy left it unset: %s", b)
	}
}

func TestAPolicyWithNoCopiesSendsNone(t *testing.T) {
	b, err := json.Marshal(Policy{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["copies"]; ok || string(got["read_only"]) != "true" {
		t.Errorf("policy %s, want read_only and no copies", b)
	}
}
