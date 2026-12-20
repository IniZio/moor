package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARunWithNeitherAPullRequestLinkNorARepositoryNamesBothForms(t *testing.T) {
	msg, status := runRefusal(fmt.Errorf("start: %w", domain.ErrBadRunInput))
	if status != http.StatusUnprocessableEntity {
		t.Errorf("status %d", status)
	}
	for _, want := range []string{"pull request link", "/pull/91", "repository", "example-org/shop-web"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q lacks %q", msg, want)
		}
	}
}
