package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const (
	boxAllowed    = "Allowed for this Box. It lasts until the Box is deleted."
	offersBox     = "&#34;action&#34;:&#34;allow_box&#34;"
	vendorRefusal = `{"task":"41","host":"api.openai.com","port":443,"method":"GET","path":"/v1/models","entry":"GET /v1/models","reason":"host_not_allowed"}`
)

// refusedOn reports body as refused by the Box proxy whose token is token, on the task or Box key.
func (h heldRig) refusedOn(t *testing.T, key domain.TaskID, token, body string) {
	t.Helper()
	body = strings.Replace(body, `"task":"41"`, `"task":"`+string(key)+`"`, 1)
	h.do(asProxy(http.MethodPost, "/internal/blocked", token, body)).has(t, http.StatusNoContent)
}

func (h heldRig) boxLines(t *testing.T, key domain.TaskID) domain.SettingsVersion {
	t.Helper()
	v, err := h.store.LatestTaskSpec(context.Background(), domain.BoxSpecFile(key))
	if err != nil {
		t.Fatalf("the lines of Box %s: %v", key, err)
	}
	return v
}

func TestAllowForThisBoxOnATaskInAHeldBoxWritesItsLinesWhichTheNextTaskThereHasToo(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, h.b.Key), working("45", domain.Running, h.b.Key))
	h.handOver(h.b.Key, "", "41")
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	h.pressAs("kai", "41", 0, "allow_box").has(t, http.StatusOK, boxAllowed)
	if v := h.boxLines(t, h.b.Key); v.N != 1 || !strings.Contains(v.Text, "fonts.example.com") || v.SavedBy != "kai" {
		t.Fatalf("the Box's lines are v%d by %s:\n%s\nwant v1 by kai with fonts.example.com", v.N, v.SavedBy, v.Text)
	}
	if !boxLine(h.policyOf(t, h.b.Key, h.box), "fonts.example.com") {
		t.Error("the Box proxy is not given the allowed host while task 41 works in it")
	}
	h.sql("UPDATE tasks SET state = 'done' WHERE id = '41'")
	h.handOver(h.b.Key, "41", "45")
	if !boxLine(h.policyOf(t, h.b.Key, h.box), "fonts.example.com") {
		t.Error("task 45, next in the Box, is not given the host allowed for the Box")
	}
	h.do(get("kai", h.specPath())).has(t, http.StatusOK, "fonts.example.com")
	h.do(get("kai", "/tasks/41")).has(t, http.StatusOK, "Allowed for this Box")
}

func TestAllowForThisBoxOnATasksOwnBoxWritesThatBoxsLines(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, ""))
	box := newTokens(h.key).mint("41", domain.BoxProxy)
	h.refusedOn(t, "41", box, fontsReport)
	h.pressAs("kai", "41", 0, "allow_box").has(t, http.StatusOK, boxAllowed)
	if v := h.boxLines(t, "41"); v.N != 1 || !strings.Contains(v.Text, "fonts.example.com") {
		t.Fatalf("task 41's Box lines are v%d:\n%s\nwant v1 with fonts.example.com", v.N, v.Text)
	}
	if !boxLine(h.policyOf(t, "41", box), "fonts.example.com") {
		t.Error("the task's Box proxy is not given the allowed host")
	}
}

type boxBlocked struct {
	ID    int64 `json:"id"`
	Count int   `json:"count"`
}

func (h heldRig) boxBlocked(t *testing.T, who string) []boxBlocked {
	t.Helper()
	got := h.do(get(who, "/api/boxes/"+strconv.FormatInt(h.b.ID, 10)+"/blocked"))
	got.has(t, http.StatusOK)
	var out struct {
		Blocked []boxBlocked `json:"blocked_requests"`
	}
	if err := json.Unmarshal([]byte(got.body), &out); err != nil {
		t.Fatal(err)
	}
	return out.Blocked
}

func (h heldRig) allowOnBox(who string, id int64) reply {
	path := "/api/boxes/" + strconv.FormatInt(h.b.ID, 10) + "/blocked/" + strconv.FormatInt(id, 10)
	return h.do(req{method: http.MethodPost, path: path, person: who, form: map[string][]string{"action": {"allow_box"}}})
}

func TestAHeldBoxWithNoTaskRecordsItsRefusalOnceAndItsMakerAllowsIt(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	rows := h.boxBlocked(t, "kai")
	if len(rows) != 1 || rows[0].Count != 2 {
		t.Fatalf("the Box lists %+v, want one refusal counted twice", rows)
	}
	h.do(get("Mia", "/api/boxes/"+strconv.FormatInt(h.b.ID, 10)+"/blocked")).has(t, http.StatusForbidden)
	h.allowOnBox("Mia", rows[0].ID).has(t, http.StatusForbidden)
	h.allowOnBox("kai", rows[0].ID).has(t, http.StatusOK, "fonts.example.com")
	if !boxLine(h.policyOf(t, h.b.Key, h.box), "fonts.example.com") {
		t.Error("the Box proxy is not given the host its maker allowed")
	}
}

func TestOnlyTheBoxsMakerIsOfferedThisBoxAndAnyoneElseIsRefused(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, ""))
	h.refusedOn(t, "41", newTokens(h.key).mint("41", domain.BoxProxy), fontsReport)
	h.do(get("kai", "/tasks/41")).has(t, http.StatusOK, offersBox, ">This Box<")
	h.do(get("Mia", "/tasks/41")).lacks(t, offersBox, ">This Box<")
	h.pressAs("Mia", "41", 0, "allow_box").has(t, http.StatusForbidden)
	if _, err := h.store.LatestTaskSpec(context.Background(), domain.BoxSpecFile("41")); err == nil {
		t.Error("a refused Allow wrote the Box's lines")
	}
}

func TestAnEventStartedTaskOffersTheRepositoryAndNoBox(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(fromSpec(working("42", domain.Running, ""), "check"))
	h.refusedOn(t, "42", newTokens(h.key).mint("42", domain.BoxProxy), fontsReport)
	page := h.do(get("kai", "/tasks/42"))
	page.has(t, http.StatusOK, "&#34;action&#34;:&#34;allow_repo&#34;")
	page.lacks(t, offersBox)
	h.pressAs("kai", "42", 0, "allow_box").has(t, http.StatusForbidden)
}

func TestAllowForThisBoxOnAModelVendorsHostAnswersWhyItMayNot(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, ""))
	h.refusedOn(t, "41", newTokens(h.key).mint("41", domain.BoxProxy), vendorRefusal)
	h.do(get("kai", "/tasks/41")).lacks(t, offersBox)
	h.pressAs("kai", "41", 0, "allow_box").has(t, http.StatusConflict, "model vendor")
	if _, err := h.store.LatestTaskSpec(context.Background(), domain.BoxSpecFile("41")); err == nil {
		t.Error("a refused line was saved")
	}
}

func TestAHeldBoxsRefusalWithNoTaskWaitsInItsMakersInboxUntilTheyAllowIt(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	id := h.boxBlocked(t, "kai")[0].ID
	page := h.do(get("kai", "/inbox"))
	page.lacks(t, "dismiss_repo")
	page.has(t, http.StatusOK, waiting(1), ">api<", `href="/boxes/api"`, "fonts.example.com", "Refused 2 times", offersBox, `hx-post="/inbox/blocked/`+strconv.FormatInt(id, 10)+`"`)
	theirs := h.do(get("Mia", "/inbox"))
	theirs.has(t, http.StatusOK, waiting(0))
	theirs.lacks(t, "fonts.example.com")
	press := func(who string) reply {
		return h.do(req{method: http.MethodPost, path: "/inbox/blocked/" + strconv.FormatInt(id, 10), person: who, form: map[string][]string{"action": {"allow_box"}, "all": {"1"}}})
	}
	press("Mia").has(t, http.StatusConflict)
	press("kai").has(t, http.StatusOK, "Allowed for this Box.")
	if v := h.boxLines(t, h.b.Key); !strings.Contains(v.Text, "fonts.example.com") || v.SavedBy != "kai" {
		t.Fatalf("the Box's lines are v%d by %s:\n%s\nwant fonts.example.com by kai", v.N, v.SavedBy, v.Text)
	}
	h.do(get("kai", "/inbox")).has(t, http.StatusOK, waiting(0))
}
