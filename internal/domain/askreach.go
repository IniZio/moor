package domain

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// PolicyPoll is how often a Box's proxy reads its policy. A saved version's hosts reach the run at the proxy's next
// read, so the sentence Ask.Decided types says within a second: raise this and that sentence changes with it.
const PolicyPoll = time.Second

// AppliedReach is what an applied task spec proposal leaves the run that asked able to reach, as Ask.Decided says it.
// Grants are the lines for GitHub, Added the hosts the run did not reach and now does, Held the hosts the proposal lists
// that the run already reached under version Since of its spec, and Removed the hosts it no longer reaches. Later is
// set when the proposal changes more than permissions, which only runs that start later get. Unread says why the rest
// is not known.
type AppliedReach struct {
	Grants      []string
	Added, Held []HostAllow
	Removed     []HostPort
	Since       int
	Later       bool
	Unread      string
}

// HostReach sorts the hosts the applied text lists, now, against the hosts the run reaches before it, was: the ones it
// did not reach or reaches for other requests, the ones it reached for the same requests, and the hosts it loses.
func HostReach(was, now []HostAllow) (added, held []HostAllow, removed []HostPort) {
	for _, h := range now {
		if slices.ContainsFunc(was, func(o HostAllow) bool { return o.String() == h.String() }) {
			held = append(held, h)
		} else {
			added = append(added, h)
		}
	}
	for _, h := range was {
		if !slices.ContainsFunc(now, func(o HostAllow) bool { return o.Host == h.Host }) {
			removed = append(removed, h.Host)
		}
	}
	return added, held, removed
}

// said is r as the clauses of the sentence the agent reads after the version is saved, with what it does next.
func (r AppliedReach) said() string {
	if r.Unread != "" {
		return ", but what it lets this run reach could not be read (" + strings.TrimSuffix(r.Unread, ".") + "). Retry the request, and if it is still refused, tell the person."
	}
	clauses := r.clauses()
	if len(clauses) == 0 {
		if !r.Later {
			return ". It changes no access for this run."
		}
		return ". It changes no access for this run. Later runs get it, this run does not. To change this run's access, propose a permissions line."
	}
	out := ", and " + clauses[0] + "."
	for _, c := range clauses[1:] {
		out += " " + strings.ToUpper(c[:1]) + c[1:] + "."
	}
	if r.Later {
		out += " Its other changes reach later runs only."
	}
	return out + r.retry()
}

// clauses are what r says the run reaches, one clause for each kind of change.
func (r AppliedReach) clauses() []string {
	var out []string
	if len(r.Grants) > 0 {
		lines := make([]string, len(r.Grants))
		for i, l := range r.Grants {
			lines[i] = strings.TrimSuffix(l, ".")
		}
		out = append(out, "this run has its access now: "+strings.Join(lines, "; "))
	}
	if len(r.Added) > 0 {
		out = append(out, "this run can now reach "+hostList(r.Added, ""))
	}
	if len(r.Held) > 0 {
		since := ""
		if r.Since > 0 {
			since = " since v" + strconv.Itoa(r.Since)
		}
		out = append(out, "this run could already reach "+hostList(r.Held, since))
	}
	if len(r.Removed) > 0 {
		gone := make([]string, len(r.Removed))
		for i, h := range r.Removed {
			gone[i] = h.String()
		}
		out = append(out, "this run can no longer reach "+strings.Join(gone, "; "))
	}
	return out
}

// retry is when the agent may try its request again: after the proxy reads a change of hosts, now for hosts it held.
func (r AppliedReach) retry() string {
	switch {
	case len(r.Added)+len(r.Removed) > 0:
		return " Its proxy reads the change within a second, so retry the request after that."
	case len(r.Held) > 0:
		return " Retry the request."
	}
	return ""
}

func hostList(hosts []HostAllow, tail string) string {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		out[i] = h.String() + tail
	}
	return strings.Join(out, "; ")
}
