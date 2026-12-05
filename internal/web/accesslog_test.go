package web

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTheLogsNeverHoldTheGrantOfAResultFileAddress(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	failing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serverError(w, r, errors.New("the store is down")) })
	h := requestLog(&out)(failing)
	for _, path := range []string{"/results/t1/2/1767225600.SECRET/report/index.html", "/results/t1/2/1767225600.SECRET/100%25.png?x=1", "/results/t1/2/1767225600.SECRET/"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	logged := out.String()
	if strings.Contains(logged, "SECRET") || strings.Count(logged, "/results/t1/2/"+grantMarker+"/") != 6 {
		t.Fatalf("the logs:\n%s", logged)
	}
}
