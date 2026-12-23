package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ErrBadToken is a proxy call whose token is not the task's, or whose task no longer runs.
var ErrBadToken = errors.New("bad proxy token")

// RefusedError is a credential's source refusing a value; Reason says why and what to do, and holds no secret.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// ProxyKind names one of a task's two proxies: the Box egress proxy or the desk proxy.
type ProxyKind string

const (
	BoxProxy  ProxyKind = "box"
	DeskProxy ProxyKind = "desk"
)

func (k ProxyKind) Valid() bool { return k == BoxProxy || k == DeskProxy }

// DenyReason is the x-deny-reason a proxy answers a refused request with.
type DenyReason string

const (
	DenyHost DenyReason = "host_not_allowed"
	// DenyRequest is a host a rule covers, with a method and path none of its entries allows.
	DenyRequest DenyReason = "request_not_allowed"
	// DenyAsk is a request an ask entry holds until a person allows it.
	DenyAsk DenyReason = "needs_approval"
	// DenyGraphQL is a GraphQL request the judge refused: not one operation, a query past the task's repositories,
	// or a mutation off the rule's list.
	DenyGraphQL DenyReason = "graphql_not_allowed"
	// DenyMerge is a request that would merge a pull request, which no rule can allow.
	DenyMerge DenyReason = "merge_not_allowed"
	// DenyPush is a push to the default branch that no push_default grant of the task spec allows, a branch delete or a
	// tag push, which no rule can allow.
	DenyPush DenyReason = "push_not_allowed"
	// DenyProtected is a push to a branch that the settings' protected_branches name, which no rule can allow.
	DenyProtected DenyReason = "branch_protected"
	// DenyShadow is a forge write of a task a Try measures. Such a task only reads the forge.
	DenyShadow     DenyReason = "shadow_unsimulated"
	DenyShadowSlow DenyReason = "shadow_push_timeout"
	// DenyForge is a call to a repository the task's forge actions do not grant: a fetch off its read set, or a call
	// the forge asked a credential for.
	DenyForge DenyReason = "forge_not_granted"
	// DenyPullOwn is an edit, close or reopen of a pull request that no moor task opened, which no rule can allow.
	DenyPullOwn DenyReason = "pull_not_own"
)

var denyReasons = []DenyReason{DenyHost, DenyRequest, DenyAsk, DenyGraphQL, DenyMerge, DenyPush, DenyProtected, DenyShadow, DenyShadowSlow, DenyForge, DenyPullOwn}

// ProxyUnderstands is what the calling proxy says it understands, each by a header it sets on its call. An earlier
// release of a proxy sets none, and is answered as it was.
type ProxyUnderstands struct {
	// PushRules is set when the proxy judges push rules.
	PushRules bool
	// Copies is set when the proxy serves the copies of a Try's arm, so it takes Policy.Copies in place of ReadOnly.
	Copies bool
}

// Policy is what one proxy of a task enforces, read from one settings version: the rules, which credentials
// of theirs are set, the task's repository, which {repo} stands for, and its read set's members, which {allowed}
// binds to. DefaultBranch is the repository's default branch, which no push may update, empty when it could not be read.
// ProtectedBranches are the other branches no push may update, from the settings' protected_branches or its preset.
type Policy struct {
	Version           int
	Repo              Repo
	Allowed           []Repo
	Rules             []Rule
	Set               map[string]bool
	DefaultBranch     string
	ProtectedBranches []BranchPattern
	// Presets are the groups of the host preset that WithPreset adds the rules of, for the Box proxy.
	Presets []HostGroup
	// ReadOnly is the Box policy of a task a Try measures: the proxy refuses its forge writes with DenyShadow. A proxy
	// that understands Copies gets it only when Copies is empty.
	ReadOnly bool
	// Copies are the task's repositories that its Try copies, for a proxy that says it understands them.
	Copies []Copy
	// Ungranted is set for a task whose forge actions grant nothing.
	Ungranted Ungranted
	// SpecVersion is the version of the task's own spec its forge grants come from.
	SpecVersion int
	Pushes      []PushTarget
	// NoOwnPush is set when the task's grant on its own repository gives no push, plain or by a rule. A portal of an
	// earlier release sends none, and a push there goes on as before.
	NoOwnPush bool
	// DefaultPush are the task spec's push_default grants: the only way a push may update a default branch.
	DefaultPush []DefaultPush
	// OwnPulls are the URLs of the pull requests that moor's tasks opened on the task's repository: besides those it
	// opens itself and those GitHub says its own account authored, the only ones the task may close.
	OwnPulls []string
}

// DefaultPush is a task spec's grant to fast-forward one repository's default branch with changes only to paths
// that one of its globs matches: * is text within one segment and ** any segments.
type DefaultPush struct {
	Repo  Repo
	Paths []string
	Rules []PushRule
	// Only is set when the rules are the whole of the push the task has on Repo: it pushes no other branch.
	Only bool
}

// PathsFor says what a push to branch may change under the grant. ok is false when no rule of it names the branch;
// any is true when a rule names it and gives no paths. isDefault is whether branch is the default branch, which
// Paths cover. Branch names compare without case, as the proxy compares refs.
func (p DefaultPush) PathsFor(branch string, isDefault bool) (paths []string, any, ok bool) {
	if isDefault && len(p.Paths) > 0 {
		paths, ok = slices.Clone(p.Paths), true
	}
	for _, r := range p.Rules {
		if !slices.ContainsFunc(r.Branches, func(b string) bool { return strings.EqualFold(b, branch) }) {
			continue
		}
		ok = true
		if len(r.Paths) == 0 {
			any = true
		}
		paths = union(paths, r.Paths)
	}
	return paths, any, ok
}

func (p DefaultPush) Names() []string {
	var out []string
	for _, r := range p.Rules {
		out = union(out, r.Branches)
	}
	return out
}

// DefaultPushOf is the push_default grant on repo, compared without case, and false when there is none.
func (p Policy) DefaultPushOf(repo Repo) (DefaultPush, bool) {
	i := slices.IndexFunc(p.DefaultPush, func(g DefaultPush) bool {
		return g.Repo.Host == repo.Host && strings.EqualFold(string(g.Repo.Path), string(repo.Path))
	})
	if i < 0 {
		return DefaultPush{}, false
	}
	return p.DefaultPush[i], true
}

// PushTarget is a repository besides the task's own that its grants give push on, and its default branch, empty when
// it could not be read.
type PushTarget struct {
	Repo          Repo
	DefaultBranch string
}

// Pushable is the push target on the task's forge whose owner/name is path, compared without case.
func (p Policy) Pushable(path string) (PushTarget, bool) {
	i := slices.IndexFunc(p.Pushes, func(t PushTarget) bool {
		return t.Repo.Host == p.Repo.Host && strings.EqualFold(string(t.Repo.Path), path)
	})
	if i < 0 {
		return PushTarget{}, false
	}
	return p.Pushes[i], true
}

// PushGranted is false for owner/name path, compared without case, when the task's grants name that repository, as
// its own or a member of its read set, and give no push there. A repository they do not name is left to the rules.
func (p Policy) PushGranted(path string) bool {
	if _, ok := p.Pushable(path); ok {
		return true
	}
	if strings.EqualFold(path, string(p.Repo.Path)) {
		return !p.NoOwnPush
	}
	_, listed := p.Lists(path)
	return !listed
}

// Lists is the member of the task's read set on its forge whose owner/name is path, compared without case.
func (p Policy) Lists(path string) (Repo, bool) {
	i := slices.IndexFunc(p.Allowed, func(r Repo) bool { return r.Host == p.Repo.Host && strings.EqualFold(string(r.Path), path) })
	if i < 0 {
		return Repo{}, false
	}
	return p.Allowed[i], true
}

// Reads is true when a rule of the policy that adds the credential names {allowed}.
func (p Policy) Reads(credential string) bool {
	return slices.ContainsFunc(p.Rules, func(r Rule) bool { return r.Credential == credential && r.Reads() })
}

const notReadableTail = " is not this task's repository, a submodule on its default branch, or a pinned skill source"

// NotReadable is the refusal of a read of path, owner/name, a repository off the task's read set.
func NotReadable(path string) string { return path + notReadableTail }

const notReadMid = " is in this task's read set, but no git rule names {allowed}, so the task cannot fetch it. "

// NotRead is the refusal of a fetch of path, a read set member, when no rule names {allowed}: rule is the git rule.
func NotRead(path, rule string) string {
	return path + notReadMid + `Add "GET /{allowed}.git/info/refs" and "POST /{allowed}.git/git-upload-pack" to the allow of rule ` + rule + " in Settings."
}

// QueryOffRepos is the refusal of a GraphQL query whose repository field names path, owner/name, a repository the
// task may not read.
func QueryOffRepos(path string) string { return "query repository " + NotReadable(path) }

// SearchOffRepos is the refusal of a GraphQL search whose query string is not kept to the task's repositories.
const SearchOffRepos = "query search must be limited to the task's repository with repo:<owner>/<name>"

// GraphQLAdvice is what a blocked row of a refused GraphQL query says instead of Allow, or false for another detail.
func GraphQLAdvice(detail string) (string, bool) {
	rest, ok := strings.CutPrefix(detail, "query ")
	if !ok {
		return "", false
	}
	if detail == SearchOffRepos {
		return "A search must be limited to the task's repository with repo:<owner>/<name>", true
	}
	if path, ok := strings.CutSuffix(strings.TrimPrefix(rest, "repository "), notReadableTail); ok && path != rest {
		return NotReadable(path), true
	}
	return "A task's GraphQL queries read only its repositories, the viewer and the schema", true
}

// ListAdvice is what a blocked row of a fetch off the read set says instead of Allow, or false for another detail.
func ListAdvice(detail string) (string, bool) {
	if path, ok := strings.CutSuffix(detail, notReadableTail); ok && path != "" {
		return detail, true
	}
	if path, add, ok := strings.Cut(detail, notReadMid); ok && path != "" {
		return strings.TrimSuffix(add, "."), true
	}
	return "", false
}

// Gives is true when a rule of the policy adds the credential and the credential is set.
func (p Policy) Gives(credential string) bool {
	return p.Set[credential] && slices.ContainsFunc(p.Rules, func(r Rule) bool { return r.Credential == credential })
}

// PolicyFor is what the proxy of kind enforces under these settings, saved as version, for a task that may read
// reads, with each credential set whose secret stored lists. The Box egress proxy takes every rule but the model ones. The desk proxy takes the portal, which portal
// names, and the model rules. The Box proxy also takes the host preset's groups, which WithPreset turns into rules.
func (s Settings) PolicyFor(kind ProxyKind, version int, portal Rule, reads ReadSet, stored []string) Policy {
	p := Policy{Version: version, Repo: reads.Own, Allowed: reads.Repos(), Set: map[string]bool{}, ProtectedBranches: s.Protected()}
	if kind == DeskProxy {
		p.Rules = append(p.Rules, portal)
	}
	for _, r := range s.Rules {
		if r.Model() != (kind == DeskProxy) {
			continue
		}
		p.Rules = append(p.Rules, r)
		if r.Credential != "" && s.CredentialSet(r.Credential, stored) {
			p.Set[r.Credential] = true
		}
	}
	if kind == BoxProxy {
		p.Presets = s.HostGroups()
	}
	return p
}

// BuildPolicyFor is what the Box egress proxy of a warm build enforces: the Box rules that add no credential, such as
// the public package hosts, and of the rules that add a GitHub App token those that let a task fetch with git,
// cut down to fetching it. A build runs the default branch's own setup, and needs no other secret and no push.
func (s Settings) BuildPolicyFor(version int, reads ReadSet, stored []string) Policy {
	p := s.PolicyFor(BoxProxy, version, Rule{}, reads, stored)
	out := Policy{Version: p.Version, Repo: reads.Own, Allowed: p.Allowed, Set: map[string]bool{}, Presets: p.Presets}
	for _, r := range p.Rules {
		c, _ := s.Credential(r.Credential)
		switch {
		case r.Credential == "":
			out.Rules = append(out.Rules, Rule{Name: r.Name, Hosts: r.Hosts, Allow: r.Allow})
		case c.App != nil && len(fetches(r.Allow)) > 0:
			out.Rules = append(out.Rules, Rule{Name: r.Name, Hosts: r.Hosts, Credential: r.Credential, Inject: r.Inject, Allow: Access{Entries: fetches(r.Allow)}})
			out.Set[r.Credential] = p.Set[r.Credential]
		}
	}
	return out
}

// fetches are the git fetch requests, GET .../info/refs and POST .../git-upload-pack, that a's entries allow.
func fetches(a Access) []Entry {
	var out []Entry
	for _, e := range a.Entries {
		for _, f := range []Entry{{Methods: []Method{"GET"}, Path: "/info/refs"}, {Methods: []Method{"POST"}, Path: "/git-upload-pack"}} {
			if p, ok := fetchPath(e, f); ok {
				out = append(out, Entry{Methods: f.Methods, Path: p})
			}
		}
	}
	return out
}

func fetchPath(e, f Entry) (string, bool) {
	if !slices.Contains(e.Methods, f.Methods[0]) {
		return "", false
	}
	if prefix, ok := strings.CutSuffix(e.Path, "/**"); ok && (prefix == "" || strings.HasSuffix(prefix, ".git")) {
		return prefix + f.Path, true
	}
	return e.Path, strings.HasSuffix(e.Path, f.Path)
}

// AnyRequest is a rule that lets every request to host and port through.
func AnyRequest(name string, host HostPattern, port int) Rule {
	return Rule{Name: name, Hosts: []HostPort{{Host: host, Port: port}}, Allow: Access{Any: true}}
}

// Suggest is the entry that would allow method on path for a task on repo: the path with {repo} where the
// repository appears. It is empty when no entry can say it, such as a path holding glob characters.
func Suggest(method Method, path string, repo Repo) string {
	segs := strings.Split(path, "/")
	want := strings.ToLower(string(repo.Path))
	for i := 0; want != "" && i+1 < len(segs); i++ {
		name, git := strings.CutSuffix(segs[i+1], ".git")
		if strings.ToLower(segs[i]+"/"+name) != want {
			continue
		}
		mark := RepoMark
		if git {
			mark += ".git"
		}
		segs = append(append(segs[:i:i], mark), segs[i+2:]...)
		break
	}
	text := string(method) + " " + strings.Join(segs, "/")
	if len(text) > 300 || strings.ContainsAny(path, "*{}") {
		return ""
	}
	if _, err := ParseEntry(text); err != nil {
		return ""
	}
	return text
}

// Decision is what a person did with a blocked request. Undecided is none yet.
type Decision string

const (
	Undecided Decision = ""
	Allowed   Decision = "allowed"
	// AllowedForTask is an Allow kept on the row: only its own task's Box policy reads it, so it ends with the task.
	AllowedForTask Decision = "allowed_task"
	// AllowedRepo is an Allow saved to the spec of the task's repository, which every task on it reads.
	AllowedRepo Decision = "allowed_repo"
	// AllowedTaskSpec is an Allow saved as a permissions.hosts line of the spec the task runs from.
	AllowedTaskSpec Decision = "allowed_task_spec"
	Dismissed       Decision = "dismissed"
	// DismissedRepo is a Dismiss for every task on the row's repository: a new refusal of the same entry on the same
	// host of a task there starts dismissed.
	DismissedRepo Decision = "dismissed_repo"
)

// Quiet tells whether a person dismissed the request, for its task or its repository: it stays refused and out of the
// Inbox, and may still be allowed.
func (b BlockedRequest) Quiet() bool { return b.Decision == Dismissed || b.Decision == DismissedRepo }

// WithTaskAllows adds the task's rows allowed for it alone. An entry joins the rule that refused it, so it carries
// only the credential that rule already adds; a host no rule covers gets a rule of its own with no credential.
func (p Policy) WithTaskAllows(list []BlockedRequest) Policy {
	p.Rules = slices.Clone(p.Rules)
	for _, b := range list {
		if b.Decision != AllowedForTask || !b.Allowable() {
			continue
		}
		i := slices.IndexFunc(p.Rules, func(r Rule) bool { return r.Name == b.Rule && r.Covers(b.Host, b.Port) })
		if i < 0 {
			p.Rules = append(p.Rules, Rule{Name: fmt.Sprintf("task-allow-%d", b.ID), Hosts: []HostPort{{Host: HostPattern(b.Host), Port: b.Port}}})
			i = len(p.Rules) - 1
		}
		p.Rules[i] = p.Rules[i].allowing(b.Entry)
	}
	return p
}

// allowing is the rule with text, an entry or *, moved off its ask list onto its allow list.
func (r Rule) allowing(text string) Rule {
	r.Ask = slices.DeleteFunc(slices.Clone(r.Ask), func(e Entry) bool { return e.String() == text })
	if text == AnyText {
		r.Allow = Access{Any: true}
		return r
	}
	if entry, err := ParseEntry(text); err == nil && !r.Allow.Any {
		r.Allow.Entries = append(slices.Clone(r.Allow.Entries), entry)
	}
	return r
}

type BlockedID int64

// TunnelMethod is the method of a refused tunnel, whose requests the proxy never saw.
const TunnelMethod Method = "CONNECT"

// BlockedHit is one request a proxy refused, as the proxy reports it. Path has no query. Rule is the rule that
// covers the host, if any, and Entry what Allow would add to it: an entry, * for a refused tunnel, or nothing
// when no entry can allow it. Detail says more, naming GraphQL fields and a repository at most, never a value.
type BlockedHit struct {
	Task   TaskID
	Proxy  ProxyKind
	Host   string
	Port   int
	Method Method
	Path   string
	Rule   string
	Entry  string
	Reason DenyReason
	Detail string
	At     time.Time
	// Resource and Grant are what the refusal keeps the task from and the grant it lacks, as Classified sets them.
	Resource Resource
	Grant    string
}

// Validate refuses a report no proxy could have made, so nothing odd lands on a task.
func (h BlockedHit) Validate() error {
	host, err := ParseHostPattern(h.Host)
	switch {
	case err != nil || strings.HasPrefix(string(host), "*"):
		return fmt.Errorf("%w: blocked host %q", ErrBadSettings, h.Host)
	case !h.Proxy.Valid() || h.Port < 1 || h.Port > 65535:
		return fmt.Errorf("%w: blocked request on proxy %q port %d", ErrBadSettings, h.Proxy, h.Port)
	case !slices.Contains(denyReasons, h.Reason):
		return fmt.Errorf("%w: deny reason %q", ErrBadSettings, h.Reason)
	case !knownMethods[h.Method] && h.Method != TunnelMethod && h.Method != CloneMethod:
		return fmt.Errorf("%w: method %q", ErrBadSettings, h.Method)
	case len(h.Path) > 512 || (h.Path != "" && !strings.HasPrefix(h.Path, "/")) || strings.ContainsFunc(h.Path+h.Detail, unicode.IsControl):
		return fmt.Errorf("%w: blocked path or detail", ErrBadSettings)
	case len(h.Detail) > 300 || (h.Rule != "" && !nameText.MatchString(h.Rule)) || !entryOK(h.Entry):
		return fmt.Errorf("%w: blocked rule, entry or detail", ErrBadSettings)
	}
	return nil
}

func entryOK(e string) bool {
	if e == "" || e == AnyText {
		return true
	}
	_, err := ParseEntry(e)
	return err == nil
}

// BlockedRequest is a refused request recorded on its task, one row per proxy, host, port, method, path and
// detail, with how many times it was refused.
type BlockedRequest struct {
	ID        BlockedID
	Task      TaskID
	Proxy     ProxyKind
	Host      string
	Port      int
	Method    Method
	Path      string
	Rule      string
	Entry     string
	Reason    DenyReason
	Detail    string
	Resource  Resource
	Grant     string
	Count     int
	FirstAt   time.Time
	LastAt    time.Time
	Decision  Decision
	DecidedBy string
	DecidedAt time.Time
}

// BlockedScope is the rows an Allow for a repository or a saved task settles: every undecided Box row of one of the
// lines' host, port and entry, refused by a host or request rule, on a task of Repo, or of the saved spec File when set.
type BlockedScope struct {
	Lines []BlockedLine
	Repo  Repo
	File  string
}

// BlockedLine is one host, port and entry an Allow writes.
type BlockedLine struct {
	Host  string
	Port  int
	Entry string
}

// Request is the row as a person reads it, such as fonts.example.com:443 GET /css.
func (b BlockedRequest) Request() string {
	text := HostPort{Host: HostPattern(b.Host), Port: b.Port}.String() + " " + string(b.Method)
	if b.Path != "" {
		text += " " + b.Path
	}
	return text
}

// Allowable is true when Allow can turn the row into an entry: a Box egress request refused by the rules, with
// an entry to add. A blocked desk request is fixed by a rule a person writes, and a merge never.
func (b BlockedRequest) Allowable() bool {
	return b.Proxy == BoxProxy && b.Entry != "" && (b.Reason == DenyHost || b.Reason == DenyRequest || b.Reason == DenyAsk)
}

// Reviewable is true for a request nobody decided yet that a person may allow somewhere, which is what the Inbox holds.
func (b BlockedRequest) Reviewable() bool {
	return b.Decision == Undecided && (b.AllowsForTask() || b.AllowsForRepo() || b.AllowsForTaskSpec())
}

// AllowsForTask tells whether a person may allow the request for its own task alone: one an org rule's ask list holds,
// which a person allows each run again. A refused host is granted by a change to a spec instead.
func (b BlockedRequest) AllowsForTask() bool { return b.Allowable() && b.Reason == DenyAsk }
