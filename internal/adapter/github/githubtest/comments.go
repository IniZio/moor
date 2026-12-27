package githubtest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReviewComment is a comment on a line of a pull request's diff, as the fake keeps it. A reply has InReplyTo, the id of the
// top-level comment it answers. Review is the id of the review the comment belongs to.
type ReviewComment struct {
	ID        int64
	Repo      string
	Number    int
	Body      string
	Author    string
	Path      string
	Line      int
	InReplyTo int64
	Review    int64
	At        time.Time
}

// Reaction is one reaction on a comment. OnReview is true for a comment on a diff and false for one in the conversation,
// whose ids GitHub numbers apart.
type Reaction struct {
	ID       int64
	Repo     string
	Comment  int64
	OnReview bool
	User     string
	Content  string
}

const userTokenPrefix = "fake-user-token-"

// UserToken is a token that acts as login: a reaction or a comment made with it is the person's, where one made with an
// installation token is the App's.
func UserToken(login string) string { return userTokenPrefix + login }

// actor is who the request's token acts as.
func actor(r *http.Request) string {
	_, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if login, ok := strings.CutPrefix(token, userTokenPrefix); ok && login != "" {
		return login
	}
	return AppLogin
}

// AddComment has a person comment in a pull request's conversation, without a delivery. It fills in what Comment leaves
// empty, and gives the comment's id.
func (f *Fake) AddComment(c Comment) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addComment(c).ID
}

func (f *Fake) addComment(c Comment) Comment {
	if c.ID == 0 {
		f.nextID++
		c.ID = f.nextID
	}
	if c.Author == "" {
		c.Author = AppLogin
	}
	if c.At.IsZero() {
		c.At = time.Now()
	}
	f.comments = append(f.comments, c)
	return c
}

// AddReviewComment has a person comment on a line of a pull request's diff, without a delivery, and gives its id.
func (f *Fake) AddReviewComment(c ReviewComment) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addReviewComment(c).ID
}

func (f *Fake) addReviewComment(c ReviewComment) ReviewComment {
	if c.ID == 0 {
		f.nextID++
		c.ID = f.nextID
	}
	if c.Review == 0 {
		f.nextID++
		c.Review = f.nextID
	}
	if c.Author == "" {
		c.Author = AppLogin
	}
	if c.At.IsZero() {
		c.At = time.Now()
	}
	f.reviews = append(f.reviews, c)
	return c
}

// RemoveComment deletes the comment with this id, in the conversation or on a diff, as its author can.
func (f *Fake) RemoveComment(id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = slices.DeleteFunc(f.comments, func(c Comment) bool { return c.ID == id })
	f.reviews = slices.DeleteFunc(f.reviews, func(c ReviewComment) bool { return c.ID == id })
}

// listReviewComments serves GET .../pulls/{n}/comments: the comments on the pull request's diff, replies included.
func (f *Fake) listReviewComments(w http.ResponseWriter, repo string, n int) {
	if !f.outage.Made && f.broken(w) {
		return
	}
	mine := []map[string]any{}
	for _, c := range f.reviews {
		if c.Repo == repo && c.Number == n {
			mine = append(mine, reviewCommentDoc(c, f.headSHA(repo, n)))
		}
	}
	reply(w, http.StatusOK, mine)
}

// ReviewComments lists the comments on diffs, replies included, oldest first.
func (f *Fake) ReviewComments() []ReviewComment {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ReviewComment(nil), f.reviews...)
}

// Reactions lists the reactions kept, oldest first.
func (f *Fake) Reactions() []Reaction {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Reaction(nil), f.reactions...)
}

// commentRoute serves a pull request's conversation comments, reactions to a comment, and replies to a comment on a diff.
func (f *Fake) commentRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	id := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	post := r.Method == http.MethodPost
	switch {
	case len(rest) == 3 && rest[0] == "issues" && rest[2] == "comments":
		f.issueComments(w, r, repo, int(id(rest[1])))
	case r.Method == http.MethodPatch && len(rest) == 3 && rest[0] == "issues" && rest[1] == "comments":
		f.editComment(w, r, id(rest[2]))
	case r.Method == http.MethodGet && len(rest) == 3 && rest[0] == "issues" && rest[1] == "comments":
		f.readComment(w, repo, id(rest[2]))
	case post && len(rest) == 4 && (rest[0] == "issues" || rest[0] == "pulls") && rest[1] == "comments" && rest[3] == "reactions":
		f.react(w, r, repo, rest[0] == "pulls", id(rest[2]))
	case r.Method == http.MethodGet && len(rest) == 3 && rest[0] == "pulls" && rest[2] == "comments":
		f.listReviewComments(w, repo, int(id(rest[1])))
	case post && len(rest) == 5 && rest[0] == "pulls" && rest[2] == "comments" && rest[4] == "replies":
		f.replyToReview(w, r, repo, int(id(rest[1])), id(rest[3]))
	default:
		return false
	}
	return true
}

func (f *Fake) issueComments(w http.ResponseWriter, r *http.Request, repo string, n int) {
	if r.Method == http.MethodGet {
		f.listComments(w, repo, n)
		return
	}
	if !f.outage.Made && f.broken(w) {
		return
	}
	body, ok := f.commentBody(w, r)
	if !ok {
		return
	}
	c := f.addComment(Comment{Repo: repo, Number: n, Body: body, Author: actor(r)})
	if f.broken(w) {
		return
	}
	reply(w, http.StatusCreated, issueCommentDoc(c))
}

// readComment serves GET .../issues/comments/{id}: the comment as it is now, or 404 for an id the repository has no
// conversation comment of, as a deleted one and one on a line of a diff are. GitHub documents 200 and 404 only.
func (f *Fake) readComment(w http.ResponseWriter, repo string, id int64) {
	if !f.outage.Made && f.broken(w) {
		return
	}
	for _, c := range f.comments {
		if c.Repo == repo && c.ID == id {
			reply(w, http.StatusOK, issueCommentDoc(c))
			return
		}
	}
	notFound(w)
}

func (f *Fake) editComment(w http.ResponseWriter, r *http.Request, id int64) {
	if f.broken(w) {
		return
	}
	body, ok := f.commentBody(w, r)
	if !ok {
		return
	}
	for i := range f.comments {
		if f.comments[i].ID == id {
			f.comments[i].Body = body
			reply(w, http.StatusOK, issueCommentDoc(f.comments[i]))
			return
		}
	}
	reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

// commentBody reads the body of a write, or fails the write while the fake is told to.
func (f *Fake) commentBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	if f.failPosts > 0 {
		f.failPosts--
		reply(w, http.StatusInternalServerError, map[string]string{"message": "the fake GitHub is told to fail"})
		return "", false
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return "", false
	}
	return in.Body, true
}

func notFound(w http.ResponseWriter) {
	reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

// hasComment tells whether the repository has a comment with this id, in the conversation or on a diff.
func (f *Fake) hasComment(repo string, id int64, onReview bool) bool {
	if onReview {
		return f.reviewComment(repo, id) != nil
	}
	for _, c := range f.comments {
		if c.Repo == repo && c.ID == id {
			return true
		}
	}
	return false
}

func (f *Fake) reviewComment(repo string, id int64) *ReviewComment {
	for i := range f.reviews {
		if f.reviews[i].Repo == repo && f.reviews[i].ID == id {
			return &f.reviews[i]
		}
	}
	return nil
}

// react serves POST .../comments/{id}/reactions: 201 for a new reaction, 200 with the existing one when the same user
// already reacted so, 404 for no such comment and 422 for a content the API does not take.
func (f *Fake) react(w http.ResponseWriter, r *http.Request, repo string, onReview bool, id int64) {
	if f.broken(w) {
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch {
	case !f.hasComment(repo, id, onReview):
		notFound(w)
	case !reactionContents[in.Content]:
		reply(w, http.StatusUnprocessableEntity, map[string]any{"message": "Validation Failed", "errors": []map[string]string{{"resource": "Reaction", "code": "custom", "field": "content", "message": "content is not included in the list"}}})
	default:
		f.keepReaction(w, Reaction{Repo: repo, Comment: id, OnReview: onReview, User: actor(r), Content: in.Content})
	}
}

func (f *Fake) keepReaction(w http.ResponseWriter, want Reaction) {
	for _, have := range f.reactions {
		if have.Repo == want.Repo && have.Comment == want.Comment && have.OnReview == want.OnReview && have.User == want.User && have.Content == want.Content {
			reply(w, http.StatusOK, reactionDoc(have, time.Now()))
			return
		}
	}
	f.nextID++
	want.ID = f.nextID
	f.reactions = append(f.reactions, want)
	reply(w, http.StatusCreated, reactionDoc(want, time.Now()))
}

// replyToReview serves POST .../pulls/{n}/comments/{id}/replies. The comment answered must be a top-level comment on that
// pull request; GitHub supports no reply to a reply.
func (f *Fake) replyToReview(w http.ResponseWriter, r *http.Request, repo string, n int, id int64) {
	if f.broken(w) {
		return
	}
	parent := f.reviewComment(repo, id)
	if parent == nil || parent.Number != n || parent.InReplyTo != 0 {
		notFound(w)
		return
	}
	body, ok := f.commentBody(w, r)
	if !ok {
		return
	}
	c := f.addReviewComment(ReviewComment{Repo: repo, Number: n, Body: body, Author: actor(r), Path: parent.Path, Line: parent.Line, InReplyTo: parent.ID})
	reply(w, http.StatusCreated, reviewCommentDoc(c, f.headSHA(repo, n)))
}

// headSHA is the head commit of a pull request the fake serves, or a stand-in for one it does not.
func (f *Fake) headSHA(repo string, n int) string {
	if pr, ok := f.prs[key(repo, n)]; ok && pr.SHA != "" {
		return pr.SHA
	}
	return "0d5e7a1b2c3d4e5f60718293a4b5c6d7e8f90a1b"
}
