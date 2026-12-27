package domain

import "slices"

// SameHosts tells whether o lists the hosts s lists, each allowing the same requests, whatever the forge grants.
// The order a document lists them in is no change.
func (s TaskSpec) SameHosts(o TaskSpec) bool {
	return slices.Equal(s.hostLines(), o.hostLines())
}

func (s TaskSpec) hostLines() []string {
	out := make([]string, 0, len(s.Hosts))
	for _, h := range s.Hosts {
		out = append(out, "host "+h.String())
	}
	slices.Sort(out)
	return out
}
