package domain

import (
	"fmt"
	"slices"
)

// SamePermissions tells whether o grants what s grants: the same forge grants, default branch pushes included, and the
// same hosts allowing the same requests. The order a document lists them in is no change.
func (s TaskSpec) SamePermissions(o TaskSpec) bool {
	return slices.Equal(s.permissionLines(), o.permissionLines())
}

// SameHosts tells whether o lists the hosts s lists, each allowing the same requests, whatever the forge grants.
// The order a document lists them in is no change.
func (s TaskSpec) SameHosts(o TaskSpec) bool {
	return slices.Equal(s.hostLines(), o.hostLines())
}

func (s TaskSpec) permissionLines() []string {
	out := make([]string, 0, len(s.Forge)+len(s.Hosts))
	for _, g := range s.Forge {
		out = append(out, fmt.Sprint("repo ", g.Here, " ", g.Repo, " ", slices.Sorted(slices.Values(g.Actions)), " ", slices.Sorted(slices.Values(g.DefaultPaths)), " ", slices.Sorted(slices.Values(ruleTexts(g.Pushes)))))
	}
	out = append(out, s.hostLines()...)
	slices.Sort(out)
	return out
}

func (s TaskSpec) hostLines() []string {
	out := make([]string, 0, len(s.Hosts))
	for _, h := range s.Hosts {
		out = append(out, "host "+h.String())
	}
	slices.Sort(out)
	return out
}
