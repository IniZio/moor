package githubtest

import (
	"cmp"
	"encoding/json"
	"fmt"
)

// PullRequestEvent is an action, such as opened or synchronize, on a pull request AddPullRequest added. Sender is who
// acted, the pull request's author when empty, and an empty DeliveryID makes a new one.
type PullRequestEvent struct {
	Action, Repo, Sender, DeliveryID string
	Number                           int
}

// SendPullRequest posts the pull_request delivery GitHub would send, headed and signed as GitHub does. Its pull request's
// user is typed Bot when the author's login ends in [bot], as Dependabot's does.
func (f *Fake) SendPullRequest(h Hook, ev PullRequestEvent) (Sent, error) {
	ev.DeliveryID = cmp.Or(ev.DeliveryID, newGUID())
	f.mu.Lock()
	doc := map[string]any{
		"action": ev.Action, "number": ev.Number, "pull_request": f.pullDoc(ev.Repo, ev.Number), "repository": f.repoDoc(ev.Repo),
		"sender":       simpleUser(cmp.Or(ev.Sender, f.prs[key(ev.Repo, ev.Number)].Author, "ana")),
		"installation": map[string]any{"id": 4242, "node_id": "MDIzOkludGVncmF0aW9uNDI0Mg=="},
	}
	f.mu.Unlock()
	body, err := json.Marshal(doc)
	if err != nil {
		return Sent{}, fmt.Errorf("encode the pull_request delivery: %w", err)
	}
	status, reply, err := post(h, "pull_request", ev.DeliveryID, body)
	return Sent{DeliveryID: ev.DeliveryID, Status: status, Reply: reply}, err
}
