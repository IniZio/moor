package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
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
