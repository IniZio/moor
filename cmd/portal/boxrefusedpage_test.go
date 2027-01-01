package main

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestAllowFromTheBoxPageWritesTheLineAndClearsTheRow(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	h.refusedOn(t, h.b.Key, h.box, strings.ReplaceAll(fontsReport, "fonts.example.com", "cdn.example.com"))
	h.do(get("kai", "/boxes/"+string(h.b.Name))).has(t, http.StatusOK, "Refused requests", "fonts.example.com", "cdn.example.com")
	id := h.boxBlocked(t, "kai")[0].ID
	path := "/boxes/" + string(h.b.Name) + "/blocked/" + strconv.FormatInt(id, 10)
	allow := map[string][]string{"action": {"allow_box"}}
	h.do(req{method: http.MethodPost, path: path, person: "Mia", form: allow}).has(t, http.StatusNotFound)
	got := h.do(req{method: http.MethodPost, path: path, person: "kai", form: allow, headers: map[string]string{"HX-Request": "true"}})
	got.has(t, http.StatusOK)
	if got.header.Get("HX-Trigger") == "" || got.header.Get("HX-Redirect") != "" {
		t.Errorf("Allow answered HX-Trigger %q, HX-Redirect %q; want the page drawn again in place, not left", got.header.Get("HX-Trigger"), got.header.Get("HX-Redirect"))
	}
	if !boxLine(h.policyOf(t, h.b.Key, h.box), "fonts.example.com") && !boxLine(h.policyOf(t, h.b.Key, h.box), "cdn.example.com") {
		t.Error("the Box proxy is given neither host after Allow")
	}
	after := h.do(get("kai", "/boxes/"+string(h.b.Name)))
	after.has(t, http.StatusOK, "Refused requests")
	if n := strings.Count(after.body, `class="mo-dl-host"`); n != 1 {
		t.Errorf("%d refused rows on the page after Allow, want the other host's alone", n)
	}
}
