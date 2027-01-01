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

// PushRulesHeader is set to 1 on each call a proxy that judges push rules makes to the portal. The portal gives a proxy
// that does not set it, of an earlier release, no push on a repository whose grant has a push rule.
const PushRulesHeader = "Moor-Push-Rules"

// Policy answers GET /internal/policy/{task}: one settings version's rules for the asking proxy, without any
// secret, the task's repository, which {repo} stands for, and its read set, which {allowed} binds to. Hosts
// and entries are in the document's own text, and an allow of ["*"] lets every request through.
type Policy struct {
	Version int    `json:"version"`
	Repo    Repo   `json:"repo"`
	Allowed []Repo `json:"allowed,omitempty"`
	// LeftOut are the submodules the read set leaves out. A proxy of an earlier release refuses them unmarked.
	LeftOut       []Repo       `json:"left_out,omitempty"`
	Rules         []PolicyRule `json:"rules"`
	DefaultBranch string       `json:"default_branch,omitempty"`
	// ProtectedBranches are the patterns of the branches no push may update, as the settings or their preset say.
	ProtectedBranches []string `json:"protected_branches,omitempty"`
	// ReadOnly is set for every task a Try measures, whose forge writes the proxy refuses unless a copy takes them.
	ReadOnly bool `json:"read_only,omitempty"`
	// Copies are the repositories of the arm's copy of GitHub for a task a Try measures, own repository first. A task
	// no Try measures has none.
	Copies []PolicyCopy `json:"copies,omitempty"`
	// Ungranted is set when the proxy withholds a forge credential for lack of a grant.
	Ungranted *Ungranted `json:"ungranted,omitempty"`
	// SpecVersion is the version of the task's own spec its grants were last written from, so a proxy mints its forge
	// tokens again once an Apply changes them. A portal of an earlier release sends none.
	SpecVersion int `json:"spec_version,omitempty"`
	// Pushes are read by no proxy of an earlier release, which refuses those pushes as before.
	Pushes []PushTarget `json:"pushes,omitempty"`
	// NoOwnPush is set when the task's grant on its own repository gives no push, plain or by a rule. A portal of an
	// earlier release sends none and a proxy of one reads none, and a push there goes on as before.
	NoOwnPush bool `json:"no_own_push,omitempty"`
	// DefaultPush are the task spec's push_default grants. A proxy of an earlier release reads none, and refuses every
	// push to a default branch as before.
	DefaultPush []DefaultPush `json:"default_push,omitempty"`
	// OwnPulls are the URLs of the pull requests moor's tasks opened on the task's repository, which the task may close
	// besides those it opens. A proxy of an earlier release reads none.
	OwnPulls []string `json:"own_pulls,omitempty"`
	// APIGrants are the repositories the task's grants open GitHub API paths on. A proxy of an earlier release reads
	// none, and opens those paths for the task's own repository alone, as its rules say.
	APIGrants []APIGrant `json:"api_grants,omitempty"`
}

// APIGrant is a repository whose GitHub API paths the task's grants open, and the grant words that open them.
type APIGrant struct {
	Host    string   `json:"host"`
	Path    string   `json:"path"`
	Actions []string `json:"actions"`
}

// PolicyCopy is one repository of the arm's copy, as the task's proxy is told of it. An empty Ref is the default branch and
// an empty Commit is no pin. PullRequests is the access the task's permissions give there, "read", "write" or empty.
type PolicyCopy struct {
	Repo         Repo   `json:"repo"`
	Ref          string `json:"ref"`
	Commit       string `json:"commit"`
	PullRequests string `json:"pull_requests"`
}

// CopyOpened is what a proxy reports to POST /internal/tasks/{id}/copies/{host}/{owner}/{name}/opened once it opened its
// copy of that repository: how long it took, in milliseconds, and how many bytes the copy held. The proxy sends numbers
// and the portal writes the words of the note.
type CopyOpened struct {
	TookMS int64 `json:"took_ms"`
	Bytes  int64 `json:"bytes"`
}

// DefaultPush is a grant to fast-forward one repository's default branch with changes only to paths the globs match.
type DefaultPush struct {
	Host  string   `json:"host"`
	Path  string   `json:"path"`
	Paths []string `json:"paths"`
	// Rules are the push rules on the repository. A proxy of an earlier release reads none.
	Rules []PushRule `json:"rules,omitempty"`
	Only  bool       `json:"only,omitempty"`
}

// PushRule allows a push to each branch it names, changing only paths a glob of Paths matches, or any path with none.
type PushRule struct {
	Branches []string `json:"branches"`
	Paths    []string `json:"paths,omitempty"`
}

// PushTarget is a repository a task may push to besides its own, with its default branch, empty when unknown.
type PushTarget struct {
	Host          string `json:"host"`
	Path          string `json:"path"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

// Ungranted names the forge credentials the proxy withholds on every call of a task whose forge actions grant nothing,
// and the task's spec that would grant them: a saved spec's name, or task/<id> for the task's own.
type Ungranted struct {
	Spec        string   `json:"spec,omitempty"`
	Box         string   `json:"box,omitempty"`
	Credentials []string `json:"credentials"`
	// GrantedOnly are added only on a call to a repository in Granted. A proxy of an earlier release reads neither.
	GrantedOnly []string `json:"granted_only,omitempty"`
	Granted     []Repo   `json:"granted,omitempty"`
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
	// GraphQLListed says the rule has the graphql_mutations key, so off GitHub's API it passes only a POST of
	// JSON to /graphql, which the proxy reads. A proxy of an earlier release ignores it, and one that gets no field reads
	// the rule as not listed.
	GraphQLListed bool `json:"graphql_listed,omitempty"`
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

// ShadowMade is what a measured task has made on its shadow forge so far, which the routes of
// /internal/tasks/{id}/copies/{host}/{owner}/{name} carry as part of wire.Copy. Bundle is a git bundle of the objects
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

// Copy is the stored copy of one repository of an arm run, as GET /internal/tasks/{id}/copies/{host}/{owner}/{name}
// gives it and PUT of the same route takes it. On a PUT, Version is the version the proxy read.
type Copy struct {
	Version int64     `json:"version"`
	Seeded  *CopySeed `json:"seeded,omitempty"`
	ShadowMade
}

// CopySeed is the repository as the arm first saw it: each ref with its commit, and the number of GitHub's newest
// issue or pull request.
type CopySeed struct {
	Refs   map[string]string `json:"refs"`
	Newest int               `json:"newest"`
}

// CopyVersion is the answer to a PUT that stored a copy, and to one that found the stored version moved, with the
// version now stored.
type CopyVersion struct {
	Version int64 `json:"version"`
}
