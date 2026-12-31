package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// boxAsk is what a fake portal heard of the last Box call.
type boxAsk struct{ method, path, body string }

// boxMakingPortal answers every /api/boxes call with the status and JSON given and keeps what it was asked.
func boxMakingPortal(t *testing.T, status int, body string) (*httptest.Server, *boxAsk) {
	t.Helper()
	var ask boxAsk
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ask = boxAsk{r.Method, r.URL.Path, string(b)}
		if body == "" {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &ask
}

const madeBoxJSON = `{"id":3,"name":"api","owner":"kai@example.com","title":"","started_by":"kai@example.com","started_by_login":"kai","state":"running","host":"engine-03"}`

func TestBoxNewPostsTheNameAndPrintsTheBoxMadeAsMoorBoxesPrintsIt(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, madeBoxJSON)
	out, errText, code := run(t, srv, "box", "new", "api")
	if code != 0 || out != "api\trunning\tengine-03\t\tkai\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want the Box's line as moor boxes prints it", code, out, errText)
	}
	if ask.method != "POST" || ask.path != "/api/boxes" || strings.ReplaceAll(ask.body, " ", "") != `{"name":"api"}` {
		t.Errorf("the portal heard %+v, want POST /api/boxes with the name", *ask)
	}
}

func TestBoxNewWithNoNameSendsNoneForMoorToPickOne(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, strings.Replace(madeBoxJSON, `"api"`, `"b7"`, 1))
	out, _, code := run(t, srv, "box", "new")
	if code != 0 || out != "b7\trunning\tengine-03\t\tkai\n" {
		t.Errorf("exit %d, out %q, want the line of the Box moor named", code, out)
	}
	if strings.ReplaceAll(ask.body, " ", "") != `{"name":""}` {
		t.Errorf("sent %q, want no name", ask.body)
	}
}

func TestBoxNewPrintsThePortalsSentenceOnARefusalAndExitsNonZero(t *testing.T) {
	for status, sentence := range map[int]string{
		http.StatusConflict:   "You already have a Box named api.",
		http.StatusBadRequest: "A Box name is a lower-case letter, then up to 19 of a-z, 0-9 and -.",
	} {
		srv, _ := boxMakingPortal(t, status, `{"error":"`+sentence+`"}`)
		out, errText, code := run(t, srv, "box", "new", "api")
		if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
			t.Errorf("%d: exit %d, out %q, err %q, want only the portal's sentence on stderr", status, code, out, errText)
		}
	}
}

func TestBoxNewTakesAtMostOneName(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, madeBoxJSON)
	if _, errText, code := run(t, srv, "box", "new", "a", "b"); code == 0 || !strings.Contains(errText, "moor box new") || ask.method != "" {
		t.Errorf("exit %d, err %q, portal %+v, want a refusal before any call", code, errText, *ask)
	}
}

func TestBoxRmDeletesTheNamedBoxAndSaysSo(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusNoContent, "")
	out, errText, code := run(t, srv, "box", "rm", "api")
	if code != 0 || out != "Deleted Box api.\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
	if ask.method != "DELETE" || ask.path != "/api/boxes/api" {
		t.Errorf("the portal heard %+v, want DELETE /api/boxes/api", *ask)
	}
}

func TestBoxRmOfAnotherPersonsBoxPrintsThePortalsSentence(t *testing.T) {
	const sentence = "Only the person who made this Box can change it."
	srv, _ := boxMakingPortal(t, http.StatusForbidden, `{"error":"`+sentence+`"}`)
	out, errText, code := run(t, srv, "box", "rm", "api")
	if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
		t.Errorf("exit %d, out %q, err %q, want the sentence on stderr", code, out, errText)
	}
}

func TestBoxRmOfAMissingBoxSaysSoInOneSentence(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusNotFound, "")
	out, errText, code := run(t, srv, "box", "rm", "ghost")
	if code != 1 || out != "" || errText != "moor: You have no Box named ghost.\n" {
		t.Errorf("exit %d, out %q, err %q", code, out, errText)
	}
}

func TestBoxRmNeedsExactlyOneName(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusNoContent, "")
	for _, args := range [][]string{{"box", "rm"}, {"box", "rm", "a", "b"}} {
		if _, errText, code := run(t, srv, args...); code == 0 || !strings.Contains(errText, "moor box rm") || ask.method != "" {
			t.Errorf("%v: exit %d, err %q, portal %+v, want a refusal before any call", args, code, errText, *ask)
		}
	}
}

func TestUsageNamesMakingAndDeletingABox(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusOK, "")
	for _, args := range [][]string{{"help"}, {"box"}, {"box", "nonesuch"}} {
		_, errText, code := run(t, srv, args...)
		if code == 0 || !strings.Contains(errText, "moor box new [NAME]") || !strings.Contains(errText, "moor box rm NAME") {
			t.Errorf("%v: exit %d, usage %q lacks moor box new and moor box rm", args, code, errText)
		}
	}
}

func TestBoxSleepAndStartPostToTheBoxAndSayWhatItIsNow(t *testing.T) {
	for verb, want := range map[string]string{"sleep": "Box api is asleep.\n", "start": "Box api is running.\n"} {
		srv, ask := boxMakingPortal(t, http.StatusNoContent, "")
		out, errText, code := run(t, srv, "box", verb, "api")
		if code != 0 || out != want || errText != "" {
			t.Errorf("%s: exit %d, out %q, err %q, want %q", verb, code, out, errText, want)
		}
		if ask.method != "POST" || ask.path != "/api/boxes/api/"+verb || ask.body != "" {
			t.Errorf("%s: the portal heard %+v, want POST /api/boxes/api/%s with no body", verb, *ask, verb)
		}
	}
}

func TestBoxSleepAndStartPrintThePortalsSentenceOnARefusalAndExitNonZero(t *testing.T) {
	for verb, refusal := range map[string]struct {
		status   int
		sentence string
	}{
		"sleep": {http.StatusForbidden, "Only the person who made this Box can change it."},
		"start": {http.StatusConflict, "No free slot to wake Box api. engine-03's 2 slots are held by 2 running tasks."},
	} {
		srv, _ := boxMakingPortal(t, refusal.status, `{"error":"`+refusal.sentence+`"}`)
		out, errText, code := run(t, srv, "box", verb, "api")
		if code != 1 || out != "" || errText != "moor: "+refusal.sentence+"\n" {
			t.Errorf("%s: exit %d, out %q, err %q, want only the portal's sentence on stderr", verb, code, out, errText)
		}
	}
}

func TestBoxSleepAndStartOfAMissingBoxSayWhichBoxIsMissing(t *testing.T) {
	for _, verb := range []string{"sleep", "start"} {
		srv, _ := boxMakingPortal(t, http.StatusNotFound, "")
		out, errText, code := run(t, srv, "box", verb, "ghost")
		if code != 1 || out != "" || errText != "moor: You have no Box named ghost.\n" {
			t.Errorf("%s: exit %d, out %q, err %q", verb, code, out, errText)
		}
	}
}

func TestBoxSleepAndStartNeedExactlyOneName(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusNoContent, "")
	for _, verb := range []string{"sleep", "start"} {
		for _, args := range [][]string{{"box", verb}, {"box", verb, "a", "b"}} {
			if _, errText, code := run(t, srv, args...); code == 0 || !strings.Contains(errText, "moor box "+verb) || ask.method != "" {
				t.Errorf("%v: exit %d, err %q, portal %+v, want a refusal before any call", args, code, errText, *ask)
			}
		}
	}
}

func TestBoxNewSendsSleepAfterAsTypedBeforeOrAfterTheName(t *testing.T) {
	for _, args := range [][]string{
		{"box", "new", "-sleep-after", "2h", "api"},
		{"box", "new", "api", "-sleep-after", "2h"},
		{"box", "new", "api", "-sleep-after=2h"},
	} {
		srv, ask := boxMakingPortal(t, http.StatusCreated, madeBoxJSON)
		out, errText, code := run(t, srv, args...)
		if code != 0 || out != "api\trunning\tengine-03\t\tkai\n" || errText != "" {
			t.Errorf("%v: exit %d, out %q, err %q", args, code, out, errText)
		}
		if ask.method != "POST" || ask.path != "/api/boxes" || strings.ReplaceAll(ask.body, " ", "") != `{"name":"api","sleep_after":"2h"}` {
			t.Errorf("%v: the portal heard %+v, want the name and sleep_after 2h", args, *ask)
		}
	}
}

func TestBoxNewSendsTheRepositoryToCheckOutInTheBox(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, madeBoxJSON)
	if _, _, code := run(t, srv, "box", "new", "api", "-repo", "example-org/shop-web"); code != 0 || strings.ReplaceAll(ask.body, " ", "") != `{"name":"api","repository":"example-org/shop-web"}` {
		t.Errorf("exit %d, sent %q, want the name and the repository", code, ask.body)
	}
}

func TestBoxNewWithNeverAndNoNameSendsNeverForTheBoxMoorNames(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, madeBoxJSON)
	if _, _, code := run(t, srv, "box", "new", "-sleep-after", "never"); code != 0 || strings.ReplaceAll(ask.body, " ", "") != `{"name":"","sleep_after":"never"}` {
		t.Errorf("exit %d, sent %q, want no name and sleep_after never", code, ask.body)
	}
}

func TestBoxNewPrintsThePortalsSentenceForABadSleepAfter(t *testing.T) {
	const sentence = `A Box sleeps after 5 minutes to 12 hours without use: send a duration such as "90m" or "2h", or "never".`
	srv, _ := boxMakingPortal(t, http.StatusBadRequest, `{"error":`+strconv.Quote(sentence)+`}`)
	out, errText, code := run(t, srv, "box", "new", "api", "-sleep-after", "soon")
	if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
		t.Errorf("exit %d, out %q, err %q, want only the portal's sentence on stderr", code, out, errText)
	}
}

func TestBoxesJSONPassesSleepAfterThrough(t *testing.T) {
	const listed = `{"boxes":[{"name":"api","state":"running","sleep_after":"2h"}]}`
	srv, _ := boxMakingPortal(t, http.StatusOK, listed)
	out, _, code := run(t, srv, "boxes", "-json")
	if code != 0 || strings.TrimSpace(out) != listed {
		t.Errorf("exit %d, out %q, want the portal's JSON as sent, sleep_after included", code, out)
	}
}

func TestUsageNamesSleepingAndStartingABox(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusOK, "")
	for _, args := range [][]string{{"help"}, {"box"}, {"box", "nonesuch"}} {
		_, errText, code := run(t, srv, args...)
		for _, want := range []string{"moor box sleep NAME", "moor box start NAME", "-sleep-after"} {
			if code == 0 || !strings.Contains(errText, want) {
				t.Errorf("%v: exit %d, usage %q lacks %s", args, code, errText, want)
			}
		}
	}
}
