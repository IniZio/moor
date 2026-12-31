package domain

import "slices"

// BoxSpecDir holds a held Box's own lines in task_specs, box/<key>: only its maker edits them, and they are never listed
// or proposed as a saved task.
const BoxSpecDir = "box/"

// BoxHostRule names the rule of each host a held Box's own lines list.
const BoxHostRule = "box-host"

// BoxSpecFile is the document of the held Box key's own lines.
func BoxSpecFile(key TaskID) string { return BoxSpecDir + string(key) }

// BoxSpec is a held Box's own lines: the hosts it may reach on top of what Settings, its repository's settings and
// the task working in it give.
type BoxSpec struct {
	Hosts []HostAllow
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

// WithBoxHosts adds the hosts of the Box's lines after every other rule, each with no credential, as WithTaskHosts
// does. A host an organisation rule that adds a credential covers is left out, since Settings may change after the
// save. The policy's version moves with the lines', so a running proxy takes an edit.
func (p Policy) WithBoxHosts(spec BoxSpec, version int, org Settings) Policy {
	p.Rules = slices.Clone(p.Rules)
	p.Version += version
	for _, h := range spec.Hosts {
		if _, keyed := org.keyedRule(h.Host); !keyed {
			p.Rules = append(p.Rules, Rule{Name: BoxHostRule, Hosts: []HostPort{h.Host}, Allow: Access{Entries: h.Allow}})
		}
	}
	return p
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
