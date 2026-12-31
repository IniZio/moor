package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const blockedListJSON = `{"blocked_requests":[
{"id":7,"proxy":"box","request":"fonts.example.com GET /css","reason":"rule","count":3,"last_at":"2026-12-31T10:00:00Z","decision":""},
{"id":9,"proxy":"box","request":"registry.example.com:8443 POST /v2/push","reason":"rule","count":1,"last_at":"2026-12-31T10:05:00Z","decision":""},
{"id":11,"proxy":"box","request":"cdn.example.com GET","reason":"rule","count":2,"last_at":"2026-12-31T10:06:00Z","decision":""},
{"id":12,"proxy":"box","request":"old.example.com GET /x","reason":"rule","count":4,"last_at":"2026-12-31T10:07:00Z","decision":"dismissed"}]}`

// blockedPortal serves the Box api's refused requests and its allow, and keeps the allow it was asked.
func blockedPortal(t *testing.T, list string, allowStatus int, allowBody string) (*httptest.Server, *[]boxAsk) {
	t.Helper()
	var asks []boxAsk
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asks = append(asks, boxAsk{r.Method, r.URL.Path, string(b)})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/boxes/api/blocked":
			_, _ = io.WriteString(w, list)
		case r.Method == http.MethodPost && r.URL.Path == "/api/boxes/api/blocked/7":
			w.WriteHeader(allowStatus)
			_, _ = io.WriteString(w, allowBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &asks
}

func TestBoxBlockedPrintsOneLineForEachRefusalNotYetDecided(t *testing.T) {
	srv, _ := blockedPortal(t, blockedListJSON, http.StatusOK, "{}")
	out, errText, code := run(t, srv, "box", "blocked", "api")
	const want = "7\tfonts.example.com\tGET\t/css\t3\n9\tregistry.example.com:8443\tPOST\t/v2/push\t1\n11\tcdn.example.com\tGET\t\t2\n"
	if code != 0 || out != want || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want %q", code, out, errText, want)
	}
}

func TestBoxBlockedWithNoneWaitingPrintsNothingAndExitsZero(t *testing.T) {
	srv, _ := blockedPortal(t, `{"blocked_requests":[]}`, http.StatusOK, "{}")
	out, errText, code := run(t, srv, "box", "blocked", "api")
	if code != 0 || out != "" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want nothing", code, out, errText)
	}
}

func TestBoxBlockedJSONPrintsTheAPIsJSONAsSent(t *testing.T) {
	srv, _ := blockedPortal(t, blockedListJSON, http.StatusOK, "{}")
	out, _, code := run(t, srv, "box", "blocked", "api", "-json")
	if code != 0 || strings.TrimSpace(out) != blockedListJSON {
		t.Errorf("exit %d, out %q, want the API's JSON as sent", code, out)
	}
}

func TestBoxBlockedOfAnUnknownBoxSaysYouHaveNoSuchBox(t *testing.T) {
	srv, _ := blockedPortal(t, "", http.StatusOK, "{}")
	out, errText, code := run(t, srv, "box", "blocked", "ghost")
	if code != 1 || out != "" || errText != "moor: You have no Box named ghost.\n" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
}

func TestBoxBlockedAndAllowNeedTheirArguments(t *testing.T) {
	srv, asks := blockedPortal(t, blockedListJSON, http.StatusOK, "{}")
	for _, args := range [][]string{{"box", "blocked"}, {"box", "blocked", "a", "b"}, {"box", "allow"}, {"box", "allow", "api"}, {"box", "allow", "api", "7", "8"}, {"box", "allow", "api", "seven"}} {
		if _, errText, code := run(t, srv, args...); code == 0 || !strings.Contains(errText, "moor box ") || len(*asks) != 0 {
			t.Errorf("%v: exit %d, err %q, asks %v, want a refusal before any call", args, code, errText, *asks)
		}
	}
}

func TestBoxAllowSendsAllowBoxForTheIDAndNamesTheHostAndVersion(t *testing.T) {
	srv, asks := blockedPortal(t, "", http.StatusOK, `{"decision":"allowed_box","host":"fonts.example.com","box":"api","version":4}`)
	out, errText, code := run(t, srv, "box", "allow", "api", "7")
	if code != 0 || out != "Allowed fonts.example.com for Box api. It is in the Box's lines as v4.\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
	if len(*asks) != 1 || (*asks)[0].method != "POST" || (*asks)[0].path != "/api/boxes/api/blocked/7" || strings.ReplaceAll((*asks)[0].body, " ", "") != `{"action":"allow_box"}` {
		t.Errorf("the portal heard %v, want one POST of allow_box", *asks)
	}
}

func TestBoxAllowWithNoVersionInTheAnswerLeavesItOut(t *testing.T) {
	srv, _ := blockedPortal(t, "", http.StatusOK, `{"decision":"allowed_box","host":"fonts.example.com"}`)
	out, _, code := run(t, srv, "box", "allow", "api", "7")
	if code != 0 || out != "Allowed fonts.example.com for Box api.\n" {
		t.Errorf("exit %d, out %q", code, out)
	}
}

func TestBoxAllowPrintsTheAPIsSentenceOnARefusalAndExitsNonZero(t *testing.T) {
	for status, sentence := range map[int]string{
		http.StatusForbidden:           "Only the person who made this Box allows for it.",
		http.StatusUnprocessableEntity: "api.openai.com is a model vendor's host, which only the desk proxy reaches",
	} {
		srv, _ := blockedPortal(t, "", status, `{"error":"`+sentence+`"}`)
		out, errText, code := run(t, srv, "box", "allow", "api", "7")
		if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
			t.Errorf("%d: exit %d, out %q, err %q, want only the API's sentence on stderr", status, code, out, errText)
		}
	}
}

func TestBoxAllowOfAnUnknownBoxSaysYouHaveNoSuchBox(t *testing.T) {
	srv, _ := blockedPortal(t, "", http.StatusOK, "{}")
	out, errText, code := run(t, srv, "box", "allow", "ghost", "7")
	if code != 1 || out != "" || errText != "moor: You have no Box named ghost.\n" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
}

func TestBoxAllowOfAnIDTheBoxDoesNotListSaysSo(t *testing.T) {
	srv, _ := blockedPortal(t, blockedListJSON, http.StatusOK, "{}")
	out, errText, code := run(t, srv, "box", "allow", "api", "99")
	if code != 1 || out != "" || errText != "moor: Box api has no refused request 99 waiting.\n" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
}

func TestUsageNamesBlockedAndAllowForABox(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusOK, "")
	for _, args := range [][]string{{"help"}, {"box"}, {"box", "nonesuch"}} {
		_, errText, code := run(t, srv, args...)
		for _, want := range []string{"moor box blocked NAME", "moor box allow NAME ID"} {
			if code == 0 || !strings.Contains(errText, want) {
				t.Errorf("%v: exit %d, usage %q lacks %s", args, code, errText, want)
			}
		}
	}
}
