package wire

import "time"

// ProxyAccess is how a task's two proxies reach the portal: its address, and a token for each proxy that
// names the task and the proxy. Only the proxies hold the proxy tokens, never the Box or the desk. TaskToken is
// the task scope's token, which the desk proxy puts on the desk's publish calls, and it opens nothing a proxy's
// token does.
type ProxyAccess struct {
	Portal    string `json:"portal"`
	BoxToken  string `json:"box_token"`
	DeskToken string `json:"desk_token"`
	TaskToken string `json:"task_token,omitempty"`
}

// Policy answers GET /internal/policy/{task}: one settings version's rules for the asking proxy, without any
// secret, the task's repository, which {repo} stands for, and its read set, which {allowed} binds to. Hosts
// and entries are in the document's own text, and an allow of ["*"] lets every request through.
type Policy struct {
	Version       int          `json:"version"`
	Repo          Repo         `json:"repo"`
	Allowed       []Repo       `json:"allowed,omitempty"`
	Rules         []PolicyRule `json:"rules"`
	DefaultBranch string       `json:"default_branch,omitempty"`
	// ProtectedBranches are the patterns of the branches no push may update, as the settings or their preset say.
	ProtectedBranches []string `json:"protected_branches,omitempty"`
	// ReadOnly is set for a task a Try measures, whose forge writes the proxy refuses.
	ReadOnly bool `json:"read_only,omitempty"`
	// Ungranted is set for a task whose forge actions grant nothing.
	Ungranted *Ungranted `json:"ungranted,omitempty"`
}

// Ungranted names the forge credentials the proxy withholds from a task whose forge actions grant nothing, and the
// task spec that would grant them, empty for a free prompt.
type Ungranted struct {
	Spec        string   `json:"spec,omitempty"`
	Credentials []string `json:"credentials"`
}

type PolicyRule struct {
	Name             string   `json:"name"`
	Hosts            []string `json:"hosts"`
	Credential       string   `json:"credential,omitempty"`
	Set              bool     `json:"set"`
	Inject           *Inject  `json:"inject,omitempty"`
	Allow            []string `json:"allow"`
	Ask              []string `json:"ask,omitempty"`
	GraphQLMutations []string `json:"graphql_mutations,omitempty"`
}

// Inject is a header and its form, or a Basic user.
type Inject struct {
	Header    string `json:"header,omitempty"`
	Form      string `json:"form,omitempty"`
	BasicUser string `json:"basic_user,omitempty"`
}

// EnvVar is one variable the settings' rules set in the Box. A placeholder holds a fake token, never a secret.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ValueRequest asks POST /internal/credentials/value for what one credential adds. Repository, owner/name, is a
// read set member other than the task's own that the request's entry bound, which gets a token of its own.
type ValueRequest struct {
	Task       string `json:"task"`
	Credential string `json:"credential"`
	Repository string `json:"repository,omitempty"`
}

// ValueReply is the value, and when it expires if it is a minted token.
type ValueReply struct {
	Value   string    `json:"value"`
	Expires time.Time `json:"expires,omitzero"`
}

// RefusedList answers GET /internal/tasks/{id}/refused: the requests the task's proxies refused so far, one entry for each
// host, port, method and path, in the order each was first refused. Reason is the plain words the Run page uses.
type RefusedList struct {
	Refused []RefusedRequest `json:"refused"`
}

type RefusedRequest struct {
	Host   string    `json:"host"`
	Port   int       `json:"port"`
	Method string    `json:"method"`
	Path   string    `json:"path,omitempty"`
	Reason string    `json:"reason"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"last_at"`
}

// OutputReport tells POST /internal/tasks/{id}/outputs about one write of the task that its forge accepted. The
// route sits under the prefix the desk's own task routes use, so the portal's ingress needs no new path.
type OutputReport struct {
	Kind  string `json:"kind"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Draft bool   `json:"draft,omitempty"`
}

// BlockedReport tells POST /internal/blocked about one request a proxy refused.
type BlockedReport struct {
	Task   string `json:"task"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Method string `json:"method"`
	Path   string `json:"path,omitempty"`
	Rule   string `json:"rule,omitempty"`
	Entry  string `json:"entry,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// ShadowMade tells POST /internal/tasks/{id}/shadow what a measured task has made on its shadow forge so far, and
// GET of the same route gives it back to a proxy that seeds the shadow again. Bundle is a git bundle of the objects
// of its branches and pull requests that the forge does not have, at most 50 MiB.
type ShadowMade struct {
	Branches []ShadowBranch `json:"branches"`
	Pulls    []ShadowPull   `json:"pulls"`
	Bundle   []byte         `json:"bundle,omitempty"`
}

// ShadowBranch is a branch a measured task pushed, at its commit, with the subjects of its commits past the default
// branch.
type ShadowBranch struct {
	Name     string   `json:"name"`
	SHA      string   `json:"sha,omitempty"`
	Subjects []string `json:"subjects,omitempty"`
}

// ShadowPull is a pull request a measured task opened on its shadow forge, at its head commit.
type ShadowPull struct {
	Number   int          `json:"number"`
	Title    string       `json:"title"`
	Head     string       `json:"head"`
	Base     string       `json:"base"`
	Body     string       `json:"body,omitempty"`
	Diff     string       `json:"diff,omitempty"`
	SHA      string       `json:"sha,omitempty"`
	Created  time.Time    `json:"created_at,omitzero"`
	Comments []ShadowNote `json:"comments,omitempty"`
	Reviews  []ShadowNote `json:"reviews,omitempty"`
}

// ShadowNote is a comment, or a review with its state, by its number on the shadow.
type ShadowNote struct {
	ID    int64     `json:"id,omitempty"`
	Body  string    `json:"body"`
	State string    `json:"state,omitempty"`
	At    time.Time `json:"at,omitzero"`
}
