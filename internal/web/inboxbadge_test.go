package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/IniZio/moor/internal/domain"
)

type failingInboxNotify struct{ Notify }

func (failingInboxNotify) InboxOf(context.Context, domain.Person, time.Time) (domain.InboxRead, error) {
	return domain.InboxRead{}, errors.New("the database is away")
}

func renderString(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	if err := c.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestTheRailInboxCountAsksAgainOnEveryPageNotOnlyWhenTheyLoad(t *testing.T) {
	three := 3
	for name, c := range map[string]string{
		"unread":          renderString(t, inboxTag(nil)),
		"count":           renderString(t, inboxTag(&three)),
		"after an action": renderString(t, inboxCounts(3, 1)),
	} {
		if !strings.Contains(c, `hx-get="/inbox/count"`) || !strings.Contains(c, "every 60s") || !strings.Contains(c, "visibilitychange") {
			t.Errorf("%s: the badge does not poll /inbox/count every 60s and on return to the tab: %s", name, c)
		}
	}
	if !strings.Contains(renderString(t, inboxTag(nil)), "load,") {
		t.Errorf("an unread badge does not ask once the page has loaded")
	}
	if strings.Contains(renderString(t, inboxTag(&three)), "load,") {
		t.Errorf("a drawn count asks again at once, though the page just read it")
	}
}

func TestTheRailInboxCountKeepsTheLastCountWhenTheInboxCannotBeRead(t *testing.T) {
	s := &server{deps: Deps{Notify: failingInboxNotify{}}}
	w := httptest.NewRecorder()
	s.inboxCount(w, httptest.NewRequest(http.MethodGet, "/inbox/count", nil))
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("a failed read answered %d %q, want 204 with no body so the last count stays", w.Code, w.Body)
	}
}
