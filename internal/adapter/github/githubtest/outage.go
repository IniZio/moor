package githubtest

import "net/http"

// Outage is how the next N calls on comments and of git push fail: with Status and RetryAfter, or with a broken connection when Status
// is 0. With Made, a comment such a call posts is there all the same, and reads of comments answer.
type Outage struct {
	N, Status  int
	RetryAfter string
	Made       bool
}

func (f *Fake) Break(o Outage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outage = o
}

func (f *Fake) broken(w http.ResponseWriter) bool {
	if f.outage.N == 0 {
		return false
	}
	f.outage.N--
	if f.outage.Status == 0 {
		panic(http.ErrAbortHandler)
	}
	if f.outage.RetryAfter != "" {
		w.Header().Set("Retry-After", f.outage.RetryAfter)
	}
	reply(w, f.outage.Status, map[string]string{"message": "No server is currently available"})
	return true
}

// listComments serves a pull request's conversation comments. A Made outage is for the posts, so a read answers.
func (f *Fake) listComments(w http.ResponseWriter, repo string, n int) {
	if !f.outage.Made && f.broken(w) {
		return
	}
	var mine []map[string]any
	for _, c := range f.comments {
		if c.Repo == repo && c.Number == n {
			mine = append(mine, issueCommentDoc(c))
		}
	}
	reply(w, http.StatusOK, mine)
}
