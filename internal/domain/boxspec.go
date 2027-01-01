package domain

import (
	"slices"
	"strings"
)

// BoxSpecDir holds a held Box's own lines in task_specs, box/<key>, never listed or proposed as a saved task.
const BoxSpecDir = "box/"

// BoxLinesExample is a Box's lines with one host and the entries it allows, and one GitHub grant: what an agent reads
// where it could not tell the format.
const BoxLinesExample = "permissions:\n  hosts:\n    - docs.example.org:443: [\"GET /**\"]\n  forge: {example-org/docs: [read]}\n"

// BoxHostRule names the rule of each host a held Box's own lines list.
const BoxHostRule = "box-host"

// BoxSpecFile is the document of the held Box key's own lines.
func BoxSpecFile(key TaskID) string { return BoxSpecDir + string(key) }

// BoxAgent saves the lines of a Box its task's agent narrowed, which take effect with no person.
const BoxAgent Person = agentName

// EventBoxRefusal is why an agent's proposal of the lines of a Box an event started is refused.
const EventBoxRefusal = "an event started this Box, so its lines take no proposal: change them through this repository's settings"

// BoxProposal is what an agent's proposal of its Box's lines came to: Saved as version Version with no person when it
// gives no more access, the same as version Version, or Ask, a proposal the Box's maker decides. A read holds Text.
type BoxProposal struct {
	Ask     Ask
	Version int
	Saved   bool
	Text    string
}

// BoxKey is the key of the Box whose lines c, a change of kind BoxKind, changes.
func (c SpecChange) BoxKey() TaskID { return TaskID(strings.TrimPrefix(c.File, BoxSpecDir)) }

// BoxSpec is a held Box's own lines: hosts it may reach and GitHub grants on top of Settings, its repository's and its
// task's, the grants written as a task spec's permissions.forge.
type BoxSpec struct {
	Hosts []HostAllow
	Forge []ForgeGrant
}

// BoxGrantRefusal says why grant g of the lines of a Box made for own may not be saved, as a person's save or Apply
// checks it: as BoxGrantRefusalOnLastReach, with the maker's repositories read within ReachStartLimit, as a task spec's Apply needs.
func BoxGrantRefusal(g ForgeGrant, own Repo, installed []Repo, maker Sight) string {
	return boxGrantRefusal(g, own, installed, func(r Repo) string { return maker.freshRefusal(r, "you cannot save a grant") })
}

// BoxGrantRefusalOnLastReach says why grant g of the lines of a Box made for own may not stand, or nothing when it may:
// its repository is one the GitHub App is installed on, and the maker, who sees with maker, pushes to it or reads it as
// the grant needs. The maker's repositories count as last read, however long ago, so a running Box keeps a grant saved
// within them, and an agent's proposal is checked while its maker is away.
func BoxGrantRefusalOnLastReach(g ForgeGrant, own Repo, installed []Repo, maker Sight) string {
	return boxGrantRefusal(g, own, installed, maker.Refusal)
}

func boxGrantRefusal(g ForgeGrant, own Repo, installed []Repo, refusal func(Repo) string) string {
	r := g.Repo
	if g.Here {
		r = own
	}
	switch {
	case r == Repo{}:
		return "\".\" names the Box's repository, and this Box has no repository: name the repository instead"
	case !slices.ContainsFunc(installed, func(i Repo) bool { return sameRepo(i, r) }):
		return "the GitHub App is not installed on " + shownRepo(r) + ", so a Box's lines cannot grant access there"
	}
	_, changes, err := Task{Repo: own}.AccessChange([]ForgeGrant{g})
	if err != nil {
		return err.Error()
	}
	return grantRefusal(changes, refusal)
}

// Grants are the grants of spec that stand when a policy is composed, as BoxGrantRefusalOnLastReach says, each "." named as own.
func (spec BoxSpec) Grants(own Repo, installed []Repo, maker Sight) []ForgeGrant {
	var out []ForgeGrant
	for _, g := range spec.Forge {
		if BoxGrantRefusalOnLastReach(g, own, installed, maker) != "" {
			continue
		}
		if g.Here {
			g.Here, g.Repo = false, own
		}
		out = append(out, g)
	}
	return out
}

// WithGrants is t holding grants on top of its own: each repository keeps what it holds and gains what they add.
func (t Task) WithGrants(grants []ForgeGrant) (Task, error) {
	more, err := ResolveGrants(grants, t.Repo)
	if err != nil || len(grants) == 0 {
		return t, err
	}
	repos := slices.Clone(t.Repos)
	for _, m := range more {
		i := slices.IndexFunc(repos, func(r TaskRepo) bool { return sameRepo(r.Repo, m.Repo) })
		switch {
		case len(m.Actions)+len(m.DefaultPaths)+len(m.Pushes) == 0:
			continue
		case i < 0:
			repos = append(repos, m)
			continue
		}
		r := repos[i]
		plain := slices.Contains(r.PlainActions(), ForgePush) || slices.Contains(m.PlainActions(), ForgePush)
		r.Actions, r.DefaultPaths = union(slices.Clone(r.Actions), m.Actions), union(slices.Clone(r.DefaultPaths), m.DefaultPaths)
		r.Pushes = unionRules(slices.Clone(r.Pushes), m.Pushes)
		r.RuleOnly = len(r.Pushes) > 0 && !plain
		repos[i] = r
	}
	t.Repos = repos
	return t, nil
}

// BoxHostRefusals lists the hosts a Box's lines may not name under these settings: one an organisation rule that adds
// a credential covers, as a repository's settings may not either.
func (s Settings) BoxHostRefusals(spec BoxSpec) []RepoSpecRefusal {
	var out []RepoSpecRefusal
	for _, h := range spec.Hosts {
		if r, ok := s.keyedRule(h.Host); ok {
			out = append(out, RepoSpecRefusal{Host: h.Host.Host, Message: "host " + h.Host.String() + " " + keyedWhy(r)})
		}
	}
	return out
}

// WithBoxHosts adds the Box's hosts last with no credential, as WithTaskHosts does, leaving out one a keyed organisation
// rule covers, since Settings may change after the save. The version moves with the lines', so a proxy takes an edit.
func (p Policy) WithBoxHosts(spec BoxSpec, version int, org Settings) Policy {
	p.Rules = slices.Clone(p.Rules)
	p.Version += version
	for _, h := range spec.StandingHosts(org) {
		p.Rules = append(p.Rules, Rule{Name: BoxHostRule, Hosts: []HostPort{h.Host}, Allow: Access{Entries: h.Allow}})
	}
	return p
}

// StandingHosts is the Box's hosts that stand under org: those no keyed organisation rule covers. The proxy and the
// Box page both list these.
func (spec BoxSpec) StandingHosts(org Settings) []HostAllow {
	var out []HostAllow
	for _, h := range spec.Hosts {
		if _, keyed := org.keyedRule(h.Host); !keyed {
			out = append(out, h)
		}
	}
	return out
}

// keyedRule is the first organisation rule that adds a credential and covers h.
func (s Settings) keyedRule(h HostPort) (Rule, bool) {
	i := slices.IndexFunc(s.Rules, func(r Rule) bool { return r.Credential != "" && r.overlaps(h) })
	if i < 0 {
		return Rule{}, false
	}
	return s.Rules[i], true
}

func keyedWhy(r Rule) string {
	return "is covered by the org service " + r.Name + ", which adds a key: change that service in settings instead"
}
