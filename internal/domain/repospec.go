package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

// BoxAddr is the etc_hosts address that stands for the Box's own address.
const BoxAddr = "box"

// RepoSpec is the document of one repository: what its tasks need that the org settings cannot say. Every key is
// optional, and the zero value changes nothing. Secrets holds one Rule per credentialed host, its Credential the
// block's name; the value is stored apart from the text, so the document never holds one.
type RepoSpec struct {
	Hosts    []HostAllow
	EtcHosts []EtcHost
	// Setup is the one-line setup command, empty when the spec names none. There is no default.
	Setup   string
	Secrets []Rule
	// Read is the extra repositories added to the read set, fetched read only.
	Read []Repo
	// Slack is the repository's slack key: the channel where a prompt starts a task on it and where a saved task that
	// notifies tells its results, and whether it is that channel's default repository.
	Slack SlackKey
	// Prompts is what a prompt started on this repository starts with.
	Prompts RepoPrompts
}

// SlackKey is the slack key of a repository's settings. It is written as the channel alone, by id or #name, or as a
// mapping of channel and default. Channel is empty for nowhere. Default marks the repository as the one a new thread in
// Channel starts on without asking which repository.
type SlackKey struct {
	Channel string
	Default bool
}

// RepoPrompts is what a prompt started on a repository starts with.
type RepoPrompts struct {
	// Forge is the GitHub access it starts with: the "." entry alone, which no entry at all, or an entry with no
	// actions, tells apart. None means the spec sets none, and a prompt starts with read.
	Forge []ForgeGrant
}

// RepoSpecKey is a key a repository spec takes and the form of its value.
type RepoSpecKey struct{ Name, Form string }

// RepoSpecKeys are the keys of a repository spec, in document order. The parser takes its keys from here, and the
// propose tool tells the agent them.
func RepoSpecKeys() []RepoSpecKey {
	return []RepoSpecKey{
		{"hosts", "list of hosts reachable with no key: a host alone allows GET and HEAD, or host: [\"GET /path/**\"]"},
		{"etc_hosts", "map of a host name to an IP address, or box for the Box's own"},
		{"setup", "the setup command, one line; there is no default"},
		{"secrets", "map of a name to {hosts, send, allow}, a key and the hosts it is sent to; its value is set on the repository's Keys tab, never here"},
		{"read", "list of extra repositories to read, as host/owner/name"},
		{"prompts", "what a prompt started on this repository starts with: permissions: {forge: {\".\": [read, push]}}, the GitHub access it gets; leave it out for read only, or write \".\": [] for none"},
		{string(NotifySlack), "the Slack channel, by id or #name, where a prompt to moor starts a task on this repository, and where saved tasks that notify slack tell their results; write {channel: \"#name\", default: true} to make this repository the one a new thread in that channel starts on with no question"},
	}
}

// ChangedKeys are the keys of the settings whose value differs between s and was, in the settings' key order. A key is
// the field whose name, written lower case with an underscore before each inner capital, is the key's name.
func (s RepoSpec) ChangedKeys(was RepoSpec) []string {
	now, before := reflect.ValueOf(s), reflect.ValueOf(was)
	var out []string
	for _, k := range RepoSpecKeys() {
		f, _ := reflect.TypeFor[RepoSpec]().FieldByNameFunc(func(n string) bool { return snakeCase(n) == k.Name })
		if !reflect.DeepEqual(now.FieldByIndex(f.Index).Interface(), before.FieldByIndex(f.Index).Interface()) {
			out = append(out, k.Name)
		}
	}
	return out
}

func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// HostAllow is a host this repository's tasks may reach with no credential, and the requests allowed to it.
type HostAllow struct {
	Host  HostPort
	Allow []Entry
}

// EtcHost is a name written to the Box's /etc/hosts. Addr is an IP address or BoxAddr.
type EtcHost struct {
	Name HostPattern
	Addr string
}

// DefaultHostAllow is what a host listed with no entries allows: reads.
func DefaultHostAllow() []Entry {
	return []Entry{{Methods: []Method{"GET", "HEAD"}, Path: "/**"}}
}

// RepoSpecSha is the SHA-256 of a spec's text, in hex, as repo_specs keeps it.
func RepoSpecSha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Key is the repository as repo_specs keeps it, host/owner/name in lower case.
func (r Repo) Key() string { return strings.ToLower(string(r.Host) + "/" + string(r.Path)) }

// Validate refuses a spec a parser could not have made.
func (s RepoSpec) Validate() error {
	if strings.ContainsAny(s.Setup, "\r\n") {
		return fmt.Errorf("%w: setup is one line", ErrBadSettings)
	}
	seen := map[string]bool{}
	for _, r := range s.Secrets {
		if r.Credential == "" || seen[r.Credential] || len(r.Hosts) == 0 {
			return fmt.Errorf("%w: secret %q is repeated or incomplete", ErrBadSettings, r.Credential)
		}
		seen[r.Credential] = true
	}
	return nil
}

// RepoSpecWrite is one save of a repository's spec as version Base+1. The store refuses any other base with
// ErrStaleSettings. A save never drops a stored secret.
type RepoSpecWrite struct {
	Repo Repo
	Base int
	Text string
	Note string
	By   Person
	At   time.Time
}

// RepoSecretSet is a person setting, or removing with no Value, the value of a secrets block of Repo's spec.
type RepoSecretSet struct {
	Repo  Repo
	Name  string
	Value string
	By    Person
}

// SecretNames are the names of the spec's secrets blocks.
func (s RepoSpec) SecretNames() []string {
	out := make([]string, len(s.Secrets))
	for i, r := range s.Secrets {
		out[i] = r.Credential
	}
	return out
}

// RepoSpecAllow is what Allow, This repository did: the hosts it added to the spec of Repo, saved as Version.
type RepoSpecAllow struct {
	Repo    Repo
	Hosts   []HostPort
	Version int
}

// RepoSpecSave is a whole document typed by a person for Repo, based on version Base.
type RepoSpecSave struct {
	Repo Repo
	SettingsSave
}

// RepoHostRule names the rule of each host a repo spec lists. A blocked row on it can take Allow, This repository.
const RepoHostRule = "repo-host"

// repoSecretRule prefixes the rule of a repo spec's secrets block, and repoCredential its credential. A colon is in no
// org credential's name, so a repo secret never takes an org credential's value.
const (
	repoSecretRule = "repo-secret-"
	repoCredential = "repo:"
)

// forgeHosts are the forge's own hosts, which only the forge token reaches.
var forgeHosts = []HostPattern{HostPattern(DefaultRepoHost), HostPattern("api." + DefaultRepoHost)}

// RepoSecretOf is the name of the secrets block a repo spec credential stands for, or false for an org credential.
func RepoSecretOf(credential string) (string, bool) {
	return strings.CutPrefix(credential, repoCredential)
}

// WithRepoSpec adds the spec of the task's repository, saved as version, after the org rules: each secrets block,
// then each host. A secrets block on a host an org rule covers is left out, and so is a host a model vendor serves or
// an org rule covers that adds a credential or allows every request, so the spec never widens what an org credential
// reaches and adds nothing to a host already open to every request. A host only credential-free org rules list paths
// for takes the spec's entries beside theirs. A secrets block whose name stored lists is set, so the proxy adds its
// value. The policy's version moves with the spec's, so a running proxy takes a new save.
func (p Policy) WithRepoSpec(spec RepoSpec, version int, stored []string) Policy {
	org := p.Rules
	p.Rules = slices.Clone(org)
	p.Set = maps.Clone(p.Set)
	if p.Set == nil {
		p.Set = map[string]bool{}
	}
	p.Version += version
	keep := func(hosts []HostPort, owns func(Rule) bool) []HostPort {
		return slices.DeleteFunc(slices.Clone(hosts), func(h HostPort) bool {
			return slices.Contains(modelHosts, h.Host) || slices.ContainsFunc(org, func(r Rule) bool { return owns(r) && r.overlaps(h) })
		})
	}
	anyRule := func(Rule) bool { return true }
	closed := func(r Rule) bool { return r.Credential != "" || r.Allow.Any }
	for _, s := range spec.Secrets {
		r := s
		r.Name, r.Credential = repoSecretRule+s.Credential, repoCredential+s.Credential
		if r.Hosts = keep(s.Hosts, anyRule); len(r.Hosts) > 0 {
			p.Rules = append(p.Rules, r)
			p.Set[r.Credential] = slices.Contains(stored, s.Credential)
		}
	}
	for _, h := range spec.Hosts {
		if hosts := keep([]HostPort{h.Host}, closed); len(hosts) > 0 {
			p.Rules = append(p.Rules, Rule{Name: RepoHostRule, Hosts: hosts, Allow: Access{Entries: h.Allow}})
		}
	}
	return p
}

// Covers is true when a rule of the settings names host and port.
func (s Settings) Covers(host string, port int) bool {
	_, ok := s.CoveringRule(host, port)
	return ok
}

// CoveringRule is the first rule of the settings that names host and port.
func (s Settings) CoveringRule(host string, port int) (Rule, bool) {
	i := slices.IndexFunc(s.Rules, func(r Rule) bool { return r.Covers(host, port) })
	if i < 0 {
		return Rule{}, false
	}
	return s.Rules[i], true
}

// overlaps is true when a host the rule names and h can match the same host and port.
func (r Rule) overlaps(h HostPort) bool {
	return slices.ContainsFunc(r.Hosts, func(o HostPort) bool { return o.Port == h.Port && o.Host.overlaps(h.Host) })
}

func (p HostPattern) overlaps(o HostPattern) bool { return p.Covers(o) || o.Covers(p) }

// RepoSpecRefusal is a host a repo spec may not name, and why.
type RepoSpecRefusal struct {
	Host    HostPattern
	Message string
}

// RepoSpecRefusals lists the hosts the spec may not name under these settings: a model vendor's, the forge's or the
// portal's, which stay on the desk proxy and the forge token, a host an org rule that adds a credential covers, and
// for a secrets block a host any org rule covers.
func (s Settings) RepoSpecRefusals(spec RepoSpec, portal HostPattern) []RepoSpecRefusal {
	var out []RepoSpecRefusal
	for _, h := range spec.Hosts {
		if why := s.hostRefusal(h.Host, portal); why != "" {
			out = append(out, RepoSpecRefusal{Host: h.Host.Host, Message: "host " + h.Host.String() + " " + why})
		}
	}
	for _, sec := range spec.Secrets {
		for _, h := range sec.Hosts {
			if why := s.secretHostRefusal(h, portal); why != "" {
				out = append(out, RepoSpecRefusal{Host: h.Host, Message: "secrets." + sec.Credential + ": host " + h.String() + " " + why})
			}
		}
	}
	return out
}

func (s Settings) hostRefusal(h HostPort, portal HostPattern) string {
	if why := s.reserved(h.Host, portal); why != "" {
		return why
	}
	if i := slices.IndexFunc(s.Rules, func(r Rule) bool { return r.Credential != "" && r.overlaps(h) }); i >= 0 {
		return "is covered by the org service " + s.Rules[i].Name + ", which adds a key: change that service in settings instead"
	}
	return ""
}

func (s Settings) secretHostRefusal(h HostPort, portal HostPattern) string {
	if why := s.reserved(h.Host, portal); why != "" {
		return why
	}
	if i := slices.IndexFunc(s.Rules, func(r Rule) bool { return r.overlaps(h) }); i >= 0 {
		return "is covered by the org service " + s.Rules[i].Name + ": change that service in settings instead"
	}
	return ""
}

// reserved says why no repo spec may name h, or nothing when one may.
func (s Settings) reserved(h, portal HostPattern) string {
	switch {
	case slices.ContainsFunc(modelHosts, h.overlaps):
		return "is a model vendor's host, which only the desk proxy reaches"
	case slices.ContainsFunc(s.forgeHosts(), h.overlaps):
		return "is GitHub's host, which only the GitHub token reaches"
	case portal != "" && h.overlaps(portal):
		return "is the portal's host, which only the desk proxy reaches"
	}
	return ""
}

// forgeHosts are the forge's own hosts and those of every rule that adds a GitHub App token.
func (s Settings) forgeHosts() []HostPattern {
	out := slices.Clone(forgeHosts)
	for _, r := range s.Rules {
		if c, ok := s.Credential(r.Credential); ok && c.App != nil {
			for _, h := range r.Hosts {
				out = append(out, h.Host)
			}
		}
	}
	return out
}
