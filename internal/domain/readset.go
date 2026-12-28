package domain

import (
	"bufio"
	"bytes"
	"path"
	"slices"
	"strings"
)

// ReadReason is why a task may read a repository.
type ReadReason string

const (
	ReadOwn       ReadReason = "its own repository"
	ReadSubmodule ReadReason = "a submodule its default branch declares"
	ReadPin       ReadReason = "a skill source the home's lock file pins"
	ReadSpec      ReadReason = "a repository its repository settings read"
	ReadGrant     ReadReason = "a repository its GitHub access grants"
)

// ReadMember is one repository a task may read, and why.
type ReadMember struct {
	Repo   Repo
	Reason ReadReason
}

// ReadSet is what one task or warm build may read: its own repository, the submodules the own repository declares on
// its default branch, and the skill sources the home's lock file pins. {allowed} binds to its members and no other.
type ReadSet struct {
	Own     Repo
	Members []ReadMember
	// LeftOut are the submodules the task's access does not cover: the App's installation does not. They are no members,
	// so the proxy still refuses their fetch, and it marks that refusal with LeftOutHeader so the checkout leaves them
	// out and goes on.
	LeftOut []Repo
}

// LeftOutHeader marks the proxy's refusal of a fetch of a repository the read set left out.
const LeftOutHeader = "X-Left-Out"

// The checkout note names the submodules it left out after the commit: LeftOutLead, the names, then LeftOutTail.
const (
	LeftOutLead = ", left out "
	LeftOutTail = " (not covered by the access of this task)"
)

// SplitLeftOut splits a checkout note's text "<what> at <commit>" and its left-out suffix, if any, into the text
// before the suffix and the names the suffix lists.
func SplitLeftOut(what string) (before, names string) {
	before, rest, ok := strings.Cut(what, LeftOutLead)
	if !ok {
		return what, ""
	}
	names, _, _ = strings.Cut(rest, " (")
	return before, names
}

// LeavesOut is true when the read set the policy came from left repo out.
func (p Policy) LeavesOut(repo Repo) bool {
	return slices.ContainsFunc(p.LeftOut, func(r Repo) bool { return sameRepo(r, repo) })
}

// NewReadSet is the read set of own. A repository named twice keeps its first reason.
func NewReadSet(own Repo, submodules, pins []Repo) ReadSet {
	s := ReadSet{Own: own}
	s.add(own, ReadOwn)
	for _, r := range submodules {
		s.add(r, ReadSubmodule)
	}
	for _, r := range pins {
		s.add(r, ReadPin)
	}
	return s
}

// WithSpecReads adds the repositories the repo spec of the own repository reads. A submodule or pinned skill source it
// reads becomes a spec read, since the read list gives it more.
func (s ReadSet) WithSpecReads(reads []Repo) ReadSet {
	s.Members = slices.Clone(s.Members)
	for _, r := range reads {
		if i := s.index(r); i > 0 {
			s.Members[i].Reason = ReadSpec
		}
		s.add(r, ReadSpec)
	}
	return s
}

// Listed is true when the repo spec of the own repository reads r.
func (s ReadSet) Listed(r Repo) bool {
	i := s.index(r)
	return i >= 0 && s.Members[i].Reason == ReadSpec
}

// SpecReads are the members the repo spec of the own repository reads.
func (s ReadSet) SpecReads() []Repo {
	var out []Repo
	for _, m := range s.Members {
		if m.Reason == ReadSpec {
			out = append(out, m.Repo)
		}
	}
	return out
}

// Has is true when r is a member.
func (s ReadSet) Has(r Repo) bool {
	return s.index(r) >= 0
}

func (s ReadSet) index(r Repo) int {
	return slices.IndexFunc(s.Members, func(m ReadMember) bool { return sameRepo(m.Repo, r) })
}

// WithGrants adds the repositories the task's forge permissions grant any action on.
func (s ReadSet) WithGrants(repos []TaskRepo) ReadSet {
	s.Members = slices.Clone(s.Members)
	for _, r := range repos {
		if len(r.Actions) > 0 {
			s.add(r.Repo, ReadGrant)
		}
	}
	return s
}

func (s *ReadSet) add(r Repo, why ReadReason) {
	if !s.Has(r) {
		s.Members = append(s.Members, ReadMember{Repo: r, Reason: why})
	}
}

// Repos are the members, own first.
func (s ReadSet) Repos() []Repo {
	out := make([]Repo, len(s.Members))
	for i, m := range s.Members {
		out[i] = m.Repo
	}
	return out
}

func sameRepo(a, b Repo) bool {
	return strings.EqualFold(string(a.Host), string(b.Host)) && strings.EqualFold(string(a.Path), string(b.Path))
}

// GitModuleRepos are the repositories a .gitmodules file names on own's forge host. A relative url resolves against
// own; a url on another host, or one that names no owner/name, counts for nothing.
func GitModuleRepos(file []byte, own Repo) []Repo {
	var out []Repo
	named := map[Repo]bool{}
	inModule := false
	sc := bufio.NewScanner(bytes.NewReader(file))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inModule = strings.HasPrefix(line, "[submodule")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !inModule || !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		// moduleRepo gives own's host and a lower-case path, so equal repositories are equal values.
		if r, ok := moduleRepo(strings.Trim(strings.TrimSpace(value), "\""), own); ok && !named[r] {
			named[r] = true
			out = append(out, r)
		}
	}
	return out
}

// moduleRepo reads one submodule url: ../name.git, https://host/owner/name, ssh://git@host/owner/name or git@host:owner/name.
func moduleRepo(url string, own Repo) (Repo, bool) {
	var host, p string
	switch {
	case strings.HasPrefix(url, "./") || strings.HasPrefix(url, "../"):
		host, p = string(own.Host), path.Join(string(own.Path), url)
	case strings.Contains(url, "://"):
		_, rest, _ := strings.Cut(url, "://")
		host, p, _ = strings.Cut(rest, "/")
	case strings.Contains(url, ":"):
		host, p, _ = strings.Cut(url, ":")
	default:
		return Repo{}, false
	}
	if _, h, ok := strings.Cut(host, "@"); ok {
		host = h
	}
	host, _, _ = strings.Cut(host, ":")
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if !strings.EqualFold(host, string(own.Host)) || strings.Count(p, "/") != 1 {
		return Repo{}, false
	}
	r, err := ParseRepo(p)
	if err != nil {
		return Repo{}, false
	}
	return Repo{Host: own.Host, Path: r.Path}, true
}
