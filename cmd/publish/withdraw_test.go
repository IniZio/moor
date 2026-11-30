package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// withdrawPortal keeps the withdrawals each call carried.
func withdrawPortal(t *testing.T) (*httptest.Server, *[][]domain.Withdrawal) {
	t.Helper()
	var got [][]domain.Withdrawal
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Withdraw []domain.Withdrawal }
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = append(got, in.Withdraw)
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 3, "url": "https://portal.example/results/7/3", "state": "done"})
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestEachWithdrawGoesWithTheReasonAfterIt(t *testing.T) {
	srv, got := withdrawPortal(t)
	var out, errw bytes.Buffer
	args := []string{pageFile(t, "<p>x</p>"), "--verdict", "ok", "--withdraw", "1", "--reason", "it showed part of a token", "--withdraw=2", "--reason=a wrong claim"}
	if code := run(args, env(srv), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	want := []domain.Withdrawal{{Version: 1, Reason: "it showed part of a token"}, {Version: 2, Reason: "a wrong claim"}}
	if len(*got) != 1 || !slices.Equal((*got)[0], want) {
		t.Fatalf("withdrawals sent %+v, want %+v", *got, want)
	}
}

func TestAPublishWithNoWithdrawSendsNone(t *testing.T) {
	srv, got := withdrawPortal(t)
	var out, errw bytes.Buffer
	if code := run([]string{pageFile(t, "<p>x</p>"), "--verdict", "ok"}, env(srv), &out, &errw); code != 0 || len(*got) != 1 || (*got)[0] != nil {
		t.Fatalf("exit %d: %s, withdrawals %+v", code, errw.String(), *got)
	}
}

func TestAWithdrawNeedsAVersionAndAReasonAndSendsNothingWithout(t *testing.T) {
	srv, got := withdrawPortal(t)
	file := pageFile(t, "<p>x</p>")
	for name, extra := range map[string][]string{
		"no reason":                   {"--withdraw", "1"},
		"a reason and no withdraw":    {"--reason", "r"},
		"two reasons":                 {"--withdraw", "1", "--reason", "r", "--reason", "s"},
		"a version that is no number": {"--withdraw", "one", "--reason", "r"},
		"version zero":                {"--withdraw", "0", "--reason", "r"},
		"an empty reason":             {"--withdraw", "1", "--reason", " "},
		"a reason of two lines":       {"--withdraw", "1", "--reason", "a\nb"},
	} {
		var out, errw bytes.Buffer
		if code := run(append([]string{file, "--verdict", "ok"}, extra...), env(srv), &out, &errw); code != 2 || !strings.Contains(errw.String(), "withdraw") {
			t.Errorf("%s: exit %d, stderr %q", name, code, errw.String())
		}
	}
	if len(*got) != 0 {
		t.Errorf("%d calls were sent", len(*got))
	}
}
