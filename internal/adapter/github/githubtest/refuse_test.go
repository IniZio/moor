package githubtest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// postToken asks the fake for an installation token naming perms, and says what it answered.
func postToken(t *testing.T, f *Fake, perms map[string]string) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{"repositories": []string{"shop-web"}, "permissions": perms})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(f.URL()+"/app/installations/4242/access_tokens", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// GitHub: "The installation access token cannot be granted permissions that the app was not granted", and a request
// that does answers 422 "Validation failed, or the endpoint has been spammed."
func TestTheFakeRefusesATokenRequestNamingAPermissionTheInstallationLacks(t *testing.T) {
	for name, c := range map[string]struct {
		grant map[string]string
		ask   map[string]string
		want  int
	}{
		"the default installation holds no commit statuses":              {nil, map[string]string{"contents": "read", "statuses": "read"}, http.StatusUnprocessableEntity},
		"the default installation holds no Dependabot alerts":            {nil, map[string]string{"vulnerability_alerts": "read"}, http.StatusUnprocessableEntity},
		"the default installation holds checks, and gives read of write": {nil, map[string]string{"contents": "read", "checks": "read"}, http.StatusCreated},
		"a granted installation refuses a permission it lacks":           {map[string]string{"contents": "read"}, map[string]string{"contents": "read", "checks": "read"}, http.StatusUnprocessableEntity},
		"a granted installation refuses write of read":                   {map[string]string{"contents": "read"}, map[string]string{"contents": "write"}, http.StatusUnprocessableEntity},
		"a granted installation gives what it holds":                     {map[string]string{"contents": "read", "statuses": "read"}, map[string]string{"contents": "read", "statuses": "read"}, http.StatusCreated},
		"a request that names none gets what the app holds":              {map[string]string{"contents": "read"}, nil, http.StatusCreated},
	} {
		f := NewForTest(t)
		if c.grant != nil {
			f.Grant(c.grant)
		}
		if got := postToken(t, f, c.ask); got != c.want {
			t.Errorf("%s: answered %d, want %d", name, got, c.want)
		}
	}
}
