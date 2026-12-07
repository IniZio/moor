package domain

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BlockedHost is every blocked request to one host and port, read as one refusal. Entries are the stored rows it
// sums, in the order they were stored.
type BlockedHost struct {
	Host     string
	Port     int
	Requests int
	Methods  []Method
	// Reason is the refusal in plain words. A host refused for more than one reason says each, the first seen first.
	Reason  string
	FirstAt time.Time
	LastAt  time.Time
	Entries []BlockedRequest
}

// Name is the host, with its port when it is not 443.
func (h BlockedHost) Name() string {
	if h.Port == 443 {
		return h.Host
	}
	return h.Host + ":" + strconv.Itoa(h.Port)
}

// BlockedHosts groups a task's blocked requests by host and port, in the order each host was first refused. It
// knows no host by name: a proxy cannot tell which refusal made a command fail and which was background traffic, so
// the order is the only claim it makes.
func BlockedHosts(list []BlockedRequest) []BlockedHost {
	var out []BlockedHost
	at := map[string]int{}
	for _, b := range list {
		key := b.Host + ":" + strconv.Itoa(b.Port)
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, BlockedHost{Host: b.Host, Port: b.Port, FirstAt: b.FirstAt, LastAt: b.LastAt})
		}
		h := &out[i]
		h.Entries = append(h.Entries, b)
		h.Requests += b.Count
		if b.FirstAt.Before(h.FirstAt) {
			h.FirstAt = b.FirstAt
		}
		if b.LastAt.After(h.LastAt) {
			h.LastAt = b.LastAt
		}
	}
	for i := range out {
		out[i].Methods, out[i].Reason = methodsAndReason(out[i].Entries)
	}
	slices.SortStableFunc(out, func(a, b BlockedHost) int { return a.FirstAt.Compare(b.FirstAt) })
	return out
}

func methodsAndReason(entries []BlockedRequest) ([]Method, string) {
	byFirst := slices.Clone(entries)
	slices.SortStableFunc(byFirst, func(a, b BlockedRequest) int { return a.FirstAt.Compare(b.FirstAt) })
	var methods []Method
	var reasons []string
	for _, b := range byFirst {
		if !slices.Contains(methods, b.Method) {
			methods = append(methods, b.Method)
		}
		if text := b.ReasonText(); !slices.Contains(reasons, text) {
			reasons = append(reasons, text)
		}
	}
	slices.SortFunc(methods, func(a, b Method) int { return cmp.Compare(a, b) })
	return methods, strings.Join(reasons, "; ")
}

func BlockedScopeOf(rows []BlockedRequest) BlockedScope {
	var s BlockedScope
	for _, b := range rows {
		if l := (BlockedLine{Host: b.Host, Port: b.Port, Entry: b.Entry}); !slices.Contains(s.Lines, l) {
			s.Lines = append(s.Lines, l)
		}
	}
	return s
}

// BlockedNote words rows as a version's note credits them, such as fonts.example.com GET /css of tasks #51, #52.
func BlockedNote(rows []BlockedRequest) string {
	var reqs, tasks []string
	for _, b := range rows {
		if !slices.Contains(reqs, b.Request()) {
			reqs = append(reqs, b.Request())
		}
		if !slices.Contains(tasks, "#"+string(b.Task)) {
			tasks = append(tasks, "#"+string(b.Task))
		}
	}
	of := " of task "
	if len(tasks) > 1 {
		of = " of tasks "
	}
	return strings.Join(reqs, ", ") + of + strings.Join(tasks, ", ")
}

// ReasonText says in plain words why the request was refused, such as "request not allowed under rule shop".
func (b BlockedRequest) ReasonText() string {
	under := ""
	if b.Rule != "" {
		under = " under rule " + b.Rule
	}
	switch b.Reason {
	case DenyHost:
		return "host not allowed"
	case DenyRequest:
		if advice, ok := ListAdvice(b.Detail); ok {
			return advice
		}
		return "request not allowed" + under
	case DenyAsk:
		return "request needs approval" + under
	case DenyGraphQL:
		return "GraphQL request not allowed" + under
	case DenyMerge:
		return "merging is never allowed"
	case DenyPush:
		return "push not allowed"
	case DenyProtected:
		return "push to a protected branch not allowed"
	case DenyShadow:
		return "write refused: a Try only reads the forge"
	case DenyForge:
		return "forge not granted: the task's forge actions grant no read"
	}
	return string(b.Reason)
}

// BlockedHostNames are the names of the first show hosts, and how many more there are.
func BlockedHostNames(hosts []BlockedHost, show int) (names []string, more int) {
	for i, h := range hosts {
		if i >= show {
			return names, len(hosts) - show
		}
		names = append(names, h.Name())
	}
	return names, 0
}
