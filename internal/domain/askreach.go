package domain

import (
	"slices"
	"strings"
	"time"
)

// PolicyPoll is how often a Box's proxy reads its policy. A read that fails keeps the policy it read before.
const PolicyPoll = time.Second

// AppliedReach is what an applied task spec proposal leaves the run that asked able to reach, as Ask.Decided says it.
// Grants are the lines for GitHub that move, Already the grants the proposal adds that the run holds already, and Hosts
// what the run reaches on each host the hosts lines name, before the Apply or after it. Later is set when the proposal
// changes more than permissions, which only runs that start later get. Unread says why the rest is not known.
type AppliedReach struct {
	Grants, Already []string
	Hosts           []HostReach
	Later           bool
	Unread          string
}

// Retry is when a request the run was refused on a host passes: never, now, or once its proxy reads the new policy, or
// only when sent from a Box, since a hosts line reaches the Box's proxy and never the desk's.
type Retry int

const (
	RetryNever Retry = iota
	RetryNow
	RetrySoon
	RetryFromBox
)

// HostReach is what the run reaches on one host, by the policy its proxy reads before and after the Apply. Gained, Held
// and Still are the requests of the host's new line that it passes only after, passes both times, or never passes, Lost
// the requests of its old line that it no longer passes, by method. Listed says the new text lists the host, Kept that
// a method of a request of the old line still passes after.
type HostReach struct {
	Host                      HostPort
	Gained, Held, Still, Lost []Entry
	Listed, Kept              bool
	Retry                     Retry
}

// Judge says whether the policy the run's proxy reads before the Apply, or after it, lets method on path at h through.
type Judge func(after bool, h HostPort, method Method, path string) bool

// ReachOf says what the run reaches on each host the hosts lines was and now name, by judge: each request of a line is
// judged by one path it covers, and refused, the requests the run was refused, say when to retry. Repo is the task's
// repository, which {repo} and {allowed} stand for.
func ReachOf(was, now []HostAllow, refused []BlockedRequest, repo Repo, judge Judge) []HostReach {
	var out []HostReach
	for _, h := range now {
		r := HostReach{Host: h.Host, Listed: true, Retry: retryOf(h.Host, refused, judge)}
		for _, e := range h.Allow {
			before, after := passes(judge, false, h.Host, e, repo), passes(judge, true, h.Host, e, repo)
			switch {
			case !after:
				r.Still = append(r.Still, e)
			case before:
				r.Held = append(r.Held, e)
			default:
				r.Gained = append(r.Gained, e)
			}
		}
		out = append(out, r.lost(lineOf(was, h.Host), judge, repo))
	}
	for _, h := range was {
		if lineOf(now, h.Host) == nil {
			r := HostReach{Host: h.Host, Retry: retryOf(h.Host, refused, judge)}
			out = append(out, r.lost(&h, judge, repo))
		}
	}
	return out
}

// lost is r with the requests of old, the host's line before, that the run no longer passes, and whether one still does.
func (r HostReach) lost(old *HostAllow, judge Judge, repo Repo) HostReach {
	if old == nil {
		return r
	}
	for _, e := range old.Allow {
		if slices.ContainsFunc(slices.Concat(r.Held, r.Gained), func(o Entry) bool { return o.String() == e.String() }) {
			continue
		}
		gone, kept := r.lostOf(e, judge, repo)
		r.Kept = r.Kept || kept
		if len(gone) > 0 {
			r.Lost = append(r.Lost, Entry{Methods: gone, Path: e.Path})
		}
	}
	return r
}

// lostOf are the methods of e that the run passed before and no longer passes, and whether one passes after.
func (r HostReach) lostOf(e Entry, judge Judge, repo Repo) (gone []Method, kept bool) {
	for _, m := range e.Methods {
		one := Entry{Methods: []Method{m}, Path: e.Path}
		after := passes(judge, true, r.Host, one, repo)
		kept = kept || after
		if !after && passes(judge, false, r.Host, one, repo) {
			gone = append(gone, m)
		}
	}
	return gone, kept
}

func lineOf(lines []HostAllow, h HostPort) *HostAllow {
	if i := slices.IndexFunc(lines, func(l HostAllow) bool { return l.Host == h }); i >= 0 {
		return &lines[i]
	}
	return nil
}

// retryOf is when a request the run was refused at h passes after the Apply, judged by the Box's policy: soon when the
// policy before still refused it, and from a Box when the desk's proxy refused it, whose policy no hosts line changes.
func retryOf(h HostPort, refused []BlockedRequest, judge Judge) Retry {
	out := RetryNever
	for _, b := range refused {
		if b.Host != string(h.Host) || b.Port != h.Port || !judge(true, h, b.Method, b.Path) {
			continue
		}
		switch {
		case b.Proxy != BoxProxy:
			return RetryFromBox
		case !judge(false, h, b.Method, b.Path):
			out = RetrySoon
		default:
			out = max(out, RetryNow)
		}
	}
	return out
}

// passes says whether every method of e passes at h on a path e covers.
func passes(judge Judge, after bool, h HostPort, e Entry, repo Repo) bool {
	path := strings.NewReplacer("{repo}", string(repo.Path), AllowedMark, string(repo.Path), "**", "x", "*", "x").Replace(e.Path)
	for _, m := range e.Methods {
		if !judge(after, h, m, path) {
			return false
		}
	}
	return len(e.Methods) > 0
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

// clauses are what r says the run reaches: its grants, then each host.
func (r AppliedReach) clauses() []string {
	var out []string
	if len(r.Grants) > 0 {
		out = append(out, "this run has its access now: "+lines(r.Grants))
	}
	if len(r.Already) > 0 {
		out = append(out, "this run already has "+lines(r.Already))
	}
	for _, h := range r.Hosts {
		out = append(out, h.clauses()...)
	}
	return out
}

func (h HostReach) clauses() []string {
	var out []string
	line := func(es []Entry) string { return HostAllow{Host: h.Host, Allow: es}.String() }
	if len(h.Gained) > 0 {
		out = append(out, "this run can now reach "+line(h.Gained))
	}
	if len(h.Held) > 0 {
		out = append(out, "this run could already reach "+line(h.Held))
	}
	if len(h.Still) > 0 {
		out = append(out, "this run still cannot reach "+line(h.Still)+", so tell the person")
	}
	if h.Listed {
		if len(h.Lost) > 0 {
			out = append(out, "this run can no longer reach "+line(h.Lost))
		}
		return out
	}
	gone := "it no longer lists " + h.Host.String()
	switch {
	case h.Kept:
		gone += ", but another rule still lets this run reach it"
	case len(h.Lost) > 0:
		gone += ", so this run can no longer reach it"
	}
	return append(out, gone)
}

// retry is when the agent may try its request again: when a request it was refused passes, at once if it passed before.
func (r AppliedReach) retry() string {
	most := RetryNever
	for _, h := range r.Hosts {
		most = max(most, h.Retry)
	}
	switch most {
	case RetryFromBox:
		return " A hosts line reaches only this task's Boxes, so send the request from a Box with box_exec in a second or two."
	case RetrySoon:
		return " Retry the request in a second or two, once moor reads the change."
	case RetryNow:
		return " Retry the request."
	case RetryNever:
	}
	return ""
}

func lines(ls []string) string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimSuffix(l, ".")
	}
	return strings.Join(out, "; ")
}
