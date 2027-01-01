package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func startHost(t *testing.T, a *app, name string) started {
	t.Helper()
	w := a.do(req{method: http.MethodPost, path: "/signin/device", json: true, body: `{"name":"` + name + `","for":"host"}`})
	var s started
	if w.code != http.StatusOK || json.Unmarshal([]byte(w.body), &s) != nil || s.DeviceCode == "" {
		t.Fatalf("a host approval's start answered %d %s", w.code, w.body)
	}
	return s
}

func pollHost(a *app, deviceCode string) reply {
	return a.do(req{method: http.MethodPost, path: "/signin/device/token", json: true, body: `{"device_code":"` + deviceCode + `","for":"host"}`})
}

// hostsOf is the hosts the person signed in to b sees, by id.
func hostsOf(t *testing.T, b *browser) map[string]machineRow {
	t.Helper()
	r := b.call(req{method: http.MethodGet, path: "/api/hosts"})
	r.has(t, http.StatusOK)
	var out struct {
		Hosts []machineRow `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	rows := map[string]machineRow{}
	for _, m := range out.Hosts {
		rows[m.ID] = m
	}
	return rows
}

type joinCredentials struct {
	ID    string   `json:"id"`
	Token string   `json:"token"`
	Key   string   `json:"key"`
	Args  []string `json:"args"`
	Login string   `json:"login"`
}

func noImageFlags(t *testing.T, args []string) {
	t.Helper()
	if strings.Contains(strings.Join(args, " "), "-image") {
		t.Errorf("the approved host's args carry an image flag: %q", args)
	}
}

func TestHostApprovalApprovedAddsTheHostAsTheApproverAndGivesTheJoinOnce(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	s := startHost(t, a, "box-1 (amd64, 8 processors)")
	pollHost(a, s.DeviceCode).has(t, http.StatusAccepted, "authorization_pending")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	if rows := hostsOf(t, b); len(rows) != 0 {
		t.Fatalf("hosts before the approval: %+v", rows)
	}
	page := b.call(req{method: http.MethodGet, path: strings.TrimPrefix(s.Complete, "https://portal.example.test")})
	page.has(t, http.StatusOK, "Add a host to", "You are signed in as ana@example.com.", "A computer asks to join as a host you add.",
		"It says it is: box-1 (amd64, 8 processors)", "own words", "It started at "+clk.Now().Format("15:04")+" UTC", s.UserCode,
		"Tasks will run on it.", "Approve only if you started this yourself just now.")
	if strings.Contains(page.body, "Approve a sign-in") || strings.Contains(page.body, "act as you") {
		t.Errorf("the host's page reads as a sign-in:\n%s", page.body)
	}
	b.decide("approve", s.UserCode).has(t, http.StatusOK, "Host approved", "Go back to its terminal.")
	if rows := hostsOf(t, b); len(rows) != 0 {
		t.Fatalf("hosts before the approval was redeemed: %+v", rows)
	}
	got := pollHost(a, s.DeviceCode)
	got.has(t, http.StatusOK)
	var c joinCredentials
	if err := json.Unmarshal([]byte(got.body), &c); err != nil || c.ID == "" || c.Token == "" || c.Key != "runner.key" || c.Login != "" {
		t.Fatalf("the approved host got %s", got.body)
	}
	noImageFlags(t, c.Args)
	if strings.Contains(got.body, "session") {
		t.Errorf("the host's answer names a session: %s", got.body)
	}
	if row, ok := hostsOf(t, b)[c.ID]; !ok || row.State != "joining" || row.EnrolledBy != "ana@example.com" {
		t.Fatalf("host %s is %+v, want ana's, joining", c.ID, row)
	}
	pollHost(a, s.DeviceCode).has(t, http.StatusBadRequest)
	if rows := hostsOf(t, b); len(rows) != 1 {
		t.Errorf("a second poll added a host: %+v", rows)
	}
	body, _ := joinBody(t, c.ID, c.Token, "box-1")
	a.do(joinReq(body)).has(t, http.StatusOK)
}

func TestHostApprovalRefusedAddsNoHost(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	s := startHost(t, a, "box-1")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	b.decide("refuse", s.UserCode).has(t, http.StatusOK, "Host refused", "Go back to its terminal.")
	pollHost(a, s.DeviceCode).has(t, http.StatusForbidden)
	if rows := hostsOf(t, b); len(rows) != 0 {
		t.Errorf("a refused host was added: %+v", rows)
	}
}

func TestHostApprovalPastItsTimeAddsNoHost(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	s := startHost(t, a, "box-1")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	clk.add(10 * time.Minute)
	b.decide("approve", s.UserCode).has(t, http.StatusNotFound)
	pollHost(a, s.DeviceCode).has(t, http.StatusBadRequest)
	if rows := hostsOf(t, b); len(rows) != 0 {
		t.Errorf("a host past its time was added: %+v", rows)
	}
}

func TestASignInApprovalGivesNoJoinAndAHostApprovalNoSession(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	b := oidcSignedIn(t, a, m, "ana@example.com")
	signIn, host := startDevice(t, a, "moor on laptop"), startHost(t, a, "box-1")
	b.decide("approve", signIn.UserCode).has(t, http.StatusOK, "Sign-in approved")
	b.decide("approve", host.UserCode).has(t, http.StatusOK, "Host approved")
	pollHost(a, signIn.DeviceCode).has(t, http.StatusBadRequest)
	if got := pollDevice(a, host.DeviceCode); got.code != http.StatusBadRequest || strings.Contains(got.body, "token") {
		t.Fatalf("a host approval polled as a sign-in gave %d %s", got.code, got.body)
	}
	if rows := hostsOf(t, b); len(rows) != 0 {
		t.Fatalf("a wrong poll added a host: %+v", rows)
	}
	pollDevice(a, signIn.DeviceCode).has(t, http.StatusOK, `"login":"ana@example.com"`)
	pollHost(a, host.DeviceCode).has(t, http.StatusOK, `"key":"runner.key"`)
}

func TestHostApprovalIsNotApprovedByACommandsOwnSignIn(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	b := oidcSignedIn(t, a, m, "ana@example.com")
	tok := approvedToken(t, a, b)
	s := startHost(t, a, "box-1")
	const refused = "A command's own sign-in cannot approve another. Open this address in a browser where you signed in."
	carried := map[string]string{"Authorization": "Bearer " + tok}
	a.do(req{method: http.MethodGet, path: "/signin/device?code=" + s.UserCode, headers: carried}).has(t, http.StatusForbidden, refused)
	a.do(req{method: http.MethodPost, path: "/signin/device/approve", form: url.Values{"code": {s.UserCode}}, headers: carried}).has(t, http.StatusForbidden, refused)
	pollHost(a, s.DeviceCode).has(t, http.StatusAccepted, "authorization_pending")
}

func TestHostApprovalStartRefusesAnUnknownPurpose(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	a.do(req{method: http.MethodPost, path: "/signin/device", json: true, body: `{"name":"box-1","for":"root"}`}).has(t, http.StatusBadRequest)
}

func TestHostApprovalThatEndsBadlySaysSoOfTheHost(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	refused, late := startHost(t, a, "box-1"), startHost(t, a, "box-2")
	oidcSignedIn(t, a, m, "ana@example.com").decide("refuse", refused.UserCode).has(t, http.StatusOK)
	pollHost(a, refused.DeviceCode).has(t, http.StatusForbidden, `"error":"The host was refused in the browser."`)
	clk.add(10 * time.Minute)
	pollHost(a, late.DeviceCode).has(t, http.StatusBadRequest, `"error":"The approval ran out of time. Run the line again."`)
}
