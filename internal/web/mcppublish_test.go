package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// gatherNowhere is the results of a replica that never gathers: the task's link is on another one.
type gatherNowhere struct{ Results }

func (gatherNowhere) Gather(context.Context, domain.TaskID, string, string) (domain.ResultManifest, error) {
	panic("gathered on a replica without the link")
}

// While the portal rolls out, the replica holding the task's link may be one release older, with no gather route: the
// desk reads that the portal is being updated and to publish again, not the older replica's 404.
func TestAPublishWhoseLinkIsOnAReplicaWithoutTheGatherRouteSaysToPublishAgain(t *testing.T) {
	older := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(older.Close)
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", RelinkWait: 50 * time.Millisecond}, Deps{
		Results: gatherNowhere{}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{holder: older.URL}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, timedServer(t, h), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	want := "the portal is being updated and the replica that reaches this task's desk cannot read its files yet. Call publish again in a minute.\n"
	if !isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
}
