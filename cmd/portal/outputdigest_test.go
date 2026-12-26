package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// publishNamedReq is publishReq to the output called name, empty for the main one.
func publishNamedReq(id, token, key, name, page string) req {
	r := publishReq(id, token, key, "ok", page)
	body, _ := json.Marshal(map[string]string{"line": "ok", "page": page, "key": key, "name": name})
	r.body = string(body)
	return r
}

// Two outputs that hold the same page under the same line are two versions, one of each output; only the same output
// again, by the same run of the tool, is the same version.
func TestTwoOutputsWithEqualContentKeepTwoVersions(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	tok := a.taskToken(id)
	const page = "<p>same</p>"
	first := decodeReceipt(t, a.do(publishNamedReq(id, tok, "k1", "", page)))
	second := decodeReceipt(t, a.do(publishNamedReq(id, tok, "k1", "cases", page)))
	if first.Version != 1 || second.Version != 2 {
		t.Fatalf("the main output and cases holding one page are versions %d and %d, want 1 and 2", first.Version, second.Version)
	}
	again := decodeReceipt(t, a.do(publishNamedReq(id, tok, "k1", "cases", page)))
	if again.Version != 2 {
		t.Errorf("the same output again by the same run of the tool made version %d, want 2", again.Version)
	}
	a.do(get("Mia", "/results/"+id+"/2")).has(t, http.StatusOK, page)
}
