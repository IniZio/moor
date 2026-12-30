package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// devicePortal answers the device flow with start as its first answer and signs in ana at the first poll. It keeps the
// name the command sent.
func devicePortal(t *testing.T, start func(base string) map[string]any) (*httptest.Server, *string) {
	t.Helper()
	var name string
	srv := httptest.NewServer(nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/signin/device":
			var in struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			name = in.Name
			_ = json.NewEncoder(w).Encode(start(srv.URL))
		case "/signin/device/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t", "login": "ana@example.com"})
		default:
			http.NotFound(w, r)
		}
	})
	t.Cleanup(srv.Close)
	return srv, &name
}

func runLogin(t *testing.T, portal string) string {
	t.Helper()
	var out, errs bytes.Buffer
	env := Env{ConfigDir: t.TempDir(), In: strings.NewReader(""), Out: &out, Err: &errs, Getenv: func(string) string { return "" }}
	if code := Run(context.Background(), []string{"login", "-portal", portal}, env); code != 0 {
		t.Fatalf("login exited %d: %s", code, errs.String())
	}
	return out.String()
}

func TestLoginOpensTheCompleteAddressToApproveAndNamesThisComputer(t *testing.T) {
	t.Parallel()
	srv, name := devicePortal(t, func(base string) map[string]any {
		return map[string]any{
			"device_code": "d", "user_code": "BCDF-GHJK", "verification_uri": base + "/signin/device",
			"verification_uri_complete": base + "/signin/device?code=BCDF-GHJK", "interval": 0, "expires_in": 5,
		}
	})
	host, _ := os.Hostname()
	if out := runLogin(t, srv.URL); out != "Open "+srv.URL+"/signin/device?code=BCDF-GHJK and approve\nSigned in as ana@example.com\n" {
		t.Fatalf("printed %q", out)
	}
	if *name != "moor on "+host {
		t.Fatalf("sent the name %q", *name)
	}
}

func TestLoginThroughGitHubStillAsksToEnterTheCode(t *testing.T) {
	t.Parallel()
	srv, _ := devicePortal(t, func(string) map[string]any {
		return map[string]any{"device_code": "d", "user_code": "ABCD-1234", "verification_uri": "https://github.com/login/device", "interval": 0, "expires_in": 5}
	})
	if out := runLogin(t, srv.URL); out != "Open https://github.com/login/device and enter ABCD-1234\nSigned in as ana@example.com\n" {
		t.Fatalf("printed %q", out)
	}
}
