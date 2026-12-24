package proxy

import (
	"io"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// Refusal is the 403 the proxy answers with for a refused request: its status and its body.
func Refusal(reason domain.DenyReason, entry, advice string) (int, string) {
	r, err := http.NewRequest(http.MethodGet, "http://fonts.example.com/css", nil)
	if err != nil {
		panic(err)
	}
	resp := deny(r, r.Method, "fonts.example.com", 80, verdict{reason: reason, entry: entry, advice: advice})
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		panic(err)
	}
	return resp.StatusCode, string(body)
}
