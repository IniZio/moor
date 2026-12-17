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

func TestTheLogsNeverHoldTheSignatureOfAResultFileAddress(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	failing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serverError(w, r, errors.New("the store is down")) })
	h := requestLog(&out)(failing)
	for _, path := range []string{"/files/t1/2/report/index.html?exp=1767225600&sig=SECRET", "/files/t1/2/100%25.png?sig=SECRET&exp=1", "/files/t1/2/a.png?SECRET"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	logged := out.String()
	if strings.Contains(logged, "SECRET") || strings.Count(logged, "?"+signatureMarker) != 3 {
		t.Fatalf("the logs:\n%s", logged)
	}
}
