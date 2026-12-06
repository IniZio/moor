package domain

import (
	"slices"
	"strings"
)

// TaskHostRule names the rule of each host a task spec lists.
const TaskHostRule = "task-host"

// TaskHostRefusal says why a task spec may not list h, or nothing when it may. Alone is a host listed with no requests.
// A model vendor's host stays on the desk proxy. The forge's hosts take only the requests the task makes, since a line
// there carries no credential and a host alone would read every public repository.
func TaskHostRefusal(h HostPort, alone bool) string {
	switch {
	case slices.ContainsFunc(modelHosts, h.Host.overlaps):
		return h.String() + " is a model vendor's host, which only the desk proxy reaches"
	case alone && slices.ContainsFunc(forgeHosts, h.Host.overlaps):
		return h.String() + ` is the forge's host: list the requests the task makes on it, such as ` + h.String() + `: ["GET /advisories/**"]`
	}
	return ""
}

// WithTaskHosts adds the hosts of the task's spec after every other rule, each with no credential. A request a rule
// before it passes keeps that rule's credential, and one only a task host passes goes out with none.
func (p Policy) WithTaskHosts(hosts []HostAllow) Policy {
	p.Rules = slices.Clone(p.Rules)
	for _, h := range hosts {
		p.Rules = append(p.Rules, Rule{Name: TaskHostRule, Hosts: []HostPort{h.Host}, Allow: Access{Entries: h.Allow}})
	}
	return p
}

// String is the host and the requests it allows, as a start record lists them.
func (h HostAllow) String() string {
	entries := make([]string, len(h.Allow))
	for i, e := range h.Allow {
		entries[i] = e.String()
	}
	return h.Host.String() + ": " + strings.Join(entries, ", ")
}

// HostLines says how the hosts a task holds move from was to now: a line for each host added or allowing other
// requests, and one for each host removed.
func HostLines(was, now []HostAllow) []string {
	var out []string
	for _, h := range now {
		if !slices.ContainsFunc(was, func(o HostAllow) bool { return o.String() == h.String() }) {
			out = append(out, "Adds host "+h.String())
		}
	}
	for _, h := range was {
		if !slices.ContainsFunc(now, func(o HostAllow) bool { return o.Host == h.Host }) {
			out = append(out, "Removes host "+h.Host.String())
		}
	}
	return out
}
