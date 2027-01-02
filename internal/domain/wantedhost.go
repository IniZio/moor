package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// HostWhy is why a task may start on one host alone, as its wait says it.
type HostWhy string

const (
	HostPrepared HostWhy = "the host it prepares"
	HostAsked    HostWhy = "the host this task asks for"
	HostDefault  HostWhy = "the default host"
)

// WantedHost is the one host t may start on, def being the organisation's default, and why. It is empty for a task any host takes.
func (t Task) WantedHost(def RunnerID) (RunnerID, HostWhy) {
	switch {
	case t.Prepare != nil:
		return t.Prepare.Machine, HostPrepared
	case t.Host != "":
		return t.Host, HostAsked
	case def != "":
		return def, HostDefault
	}
	return "", ""
}

// Joined tells a host that joined and was not revoked, which work may name.
func (m Machine) Joined() bool { return m.Name != "" && m.RevokedAt.IsZero() }

func DefaultHost(ms []Machine) RunnerID {
	if i := slices.IndexFunc(ms, func(m Machine) bool { return m.Default }); i >= 0 {
		return ms[i].ID
	}
	return ""
}

// UnusableHost is the sentence a person reads when the host they named cannot take work.
type UnusableHost string

func (r UnusableHost) Error() string { return string(r) }

// HostNamed is the joined host ref names by its name or id, or else an UnusableHost.
func HostNamed(ms []Machine, ref string) (Machine, error) {
	var names []string
	for _, m := range ms {
		named := string(m.ID) == ref || m.Name == ref
		switch {
		case named && m.Joined():
			return m, nil
		case named && !m.RevokedAt.IsZero():
			return Machine{}, UnusableHost(fmt.Sprintf("Host %s was revoked.", cmp.Or(m.Name, ref)))
		case m.Joined():
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		return Machine{}, UnusableHost(fmt.Sprintf("There is no host %s.", ref))
	}
	return Machine{}, UnusableHost(fmt.Sprintf("There is no host %s. The hosts are %s.", ref, strings.Join(names, ", ")))
}
