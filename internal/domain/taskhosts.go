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
	case alone && forgeHost(h.Host):
		return h.String() + ` is GitHub's host: list the requests the task makes on it, such as ` + h.String() + `: ["GET /advisories/**"]`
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

// TaskSpecAllow is what Allow, This saved task saved: Line in the spec in File, as Version.
type TaskSpecAllow struct {
	File    string
	Line    HostAllow
	Version int
}

// BoxAllow is what Allow, This Box saved: Line in the lines of the Box of key Box, as Version.
type BoxAllow struct {
	Box     TaskID
	Line    HostAllow
	Version int
}

// BoxKey is the key of the Box t works in: the held Box it was started in, else the Box moor made for it.
func (t Task) BoxKey() TaskID {
	if t.InBox != "" {
		return t.InBox
	}
	return t.ID
}

// Alone tells whether h allows reads and nothing else, as a host listed alone does.
func (h HostAllow) Alone() bool {
	return slices.EqualFunc(h.Allow, DefaultHostAllow(), func(a, b Entry) bool { return a.String() == b.String() })
}

// Joined is h allowing the requests o allows too, each entry once.
func (h HostAllow) Joined(o HostAllow) HostAllow {
	out := HostAllow{Host: h.Host, Allow: slices.Clone(h.Allow)}
	for _, e := range o.Allow {
		if !slices.ContainsFunc(out.Allow, func(x Entry) bool { return x.String() == e.String() }) {
			out.Allow = append(out.Allow, e)
		}
	}
	return out
}

// BoxLine is the permissions.hosts line Allow, This Box or This saved task writes for b, and false when no line can say it. Off the
// forge's hosts it is the host alone, which reads it, with the refused request beside the reads when they do not cover
// it. On a forge host it is the refused request alone, since a line there may not read the whole host.
func (b BlockedRequest) BoxLine() (HostAllow, bool) {
	host := HostPort{Host: HostPattern(b.Host), Port: b.Port}
	line := HostAllow{Host: host, Allow: DefaultHostAllow()}
	reads := b.Entry == AnyText || b.Method == "GET" || b.Method == "HEAD"
	entry, err := ParseEntry(b.Entry)
	switch {
	case (forgeHost(host.Host) || !reads) && err != nil:
		return HostAllow{}, false
	case forgeHost(host.Host):
		line.Allow = []Entry{entry}
	case !reads:
		line.Allow = append(line.Allow, entry)
	}
	return line, true
}

// AllowsForBox tells whether a person may allow the request by a line in the lines of the Box it was refused in, or
// in the saved task its task runs from: a refused host or request whose line a Box or a saved task may hold.
func (b BlockedRequest) AllowsForBox() bool {
	line, ok := b.BoxLine()
	return ok && TaskHostRefusal(line.Host, line.Alone()) == "" && b.Allowable() && b.Reason != DenyAsk
}

// AllowsForRepo tells whether a person may allow the request by a line in its repository's spec: a refused host or
// request off the forge's hosts.
func (b BlockedRequest) AllowsForRepo() bool {
	return b.Allowable() && b.Reason != DenyAsk && !forgeHost(HostPattern(b.Host))
}

func forgeHost(h HostPattern) bool { return slices.ContainsFunc(forgeHosts, h.overlaps) }

// WithSpecAllows is hosts, the lines a task holds from its spec, joined by the line of each row of list allowed for its
// task spec. A saved spec's new version reaches only the tasks that start later, so the row carries it to this run.
func WithSpecAllows(hosts []HostAllow, list []BlockedRequest) []HostAllow {
	out := slices.Clone(hosts)
	for _, b := range list {
		line, ok := b.BoxLine()
		if b.Decision != AllowedTaskSpec || !ok {
			continue
		}
		if i := slices.IndexFunc(out, func(h HostAllow) bool { return h.Host == line.Host }); i >= 0 {
			out[i] = out[i].Joined(line)
		} else {
			out = append(out, line)
		}
	}
	return out
}
