package domain

import (
	"strings"
	"testing"
)

func hostLine(t *testing.T, line string) HostAllow {
	t.Helper()
	text, rest, _ := strings.Cut(line, " ")
	host, err := ParseHostPort(text)
	if err != nil {
		t.Fatal(err)
	}
	return HostAllow{Host: host, Allow: []Entry{mustEntry(t, rest)}}
}

func mustEntry(t *testing.T, s string) Entry {
	t.Helper()
	e, err := ParseEntry(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestWhatAnAppliedProposalLetsTheRunReachIsSaidOnceForEachKindOfChange(t *testing.T) {
	hn := hostLine(t, "hacker-news.firebaseio.com GET /**")
	a := proposalOf(OwnSpecDir + "812")
	head := "Applied: v34 of this task's stored prompt is saved"
	for name, c := range map[string]struct {
		reach AppliedReach
		want  string
	}{
		"a host the run did not reach": {
			AppliedReach{Added: []HostAllow{hn}},
			head + ", and this run can now reach hacker-news.firebaseio.com: GET /**. Its proxy reads the change within a second, so retry the request after that.",
		},
		"a host it reached already": {
			AppliedReach{Held: []HostAllow{hn}, Since: 2},
			head + ", and this run could already reach hacker-news.firebaseio.com: GET /** since v2. Retry the request.",
		},
		"a grant and a host": {
			AppliedReach{Grants: []string{"Adds read on docs-site"}, Added: []HostAllow{hn}},
			head + ", and this run has its access now: Adds read on docs-site. This run can now reach hacker-news.firebaseio.com: GET /**. " +
				"Its proxy reads the change within a second, so retry the request after that.",
		},
		"a host removed": {
			AppliedReach{Removed: []HostPort{hn.Host}},
			head + ", and this run can no longer reach hacker-news.firebaseio.com. Its proxy reads the change within a second, so retry the request after that.",
		},
		"a host and a prompt change": {
			AppliedReach{Added: []HostAllow{hn}, Later: true},
			head + ", and this run can now reach hacker-news.firebaseio.com: GET /**. Its other changes reach later runs only. " +
				"Its proxy reads the change within a second, so retry the request after that.",
		},
		"a prompt change alone": {
			AppliedReach{Later: true},
			head + ". It changes no access for this run. Later runs get it, this run does not. To change this run's access, propose a permissions line.",
		},
		"the same permissions": {AppliedReach{}, head + ". It changes no access for this run."},
		"a change it could not read": {
			AppliedReach{Unread: "task spec v9 is not stored."},
			head + ", but what it lets this run reach could not be read (task spec v9 is not stored). Retry the request, and if it is still refused, tell the person.",
		},
	} {
		if got := a.Decided(ApplyAnswer, 34, c.reach); got != c.want {
			t.Errorf("%s: typed %q, want %q", name, got, c.want)
		}
		if strings.Contains(a.Decided(ApplyAnswer, 34, c.reach), "No change to access") {
			t.Errorf("%s: an Apply is typed no change to access", name)
		}
	}
}

func TestTheProxyReadsItsPolicyWithinTheSecondTheSentenceNames(t *testing.T) {
	if PolicyPoll > 1e9 {
		t.Fatalf("the proxy polls every %s, but Decided says it reads a change within a second", PolicyPoll)
	}
}

func TestHostReachSortsTheHostsByWhetherTheRunReachedThem(t *testing.T) {
	a, b, c := hostLine(t, "a.example.org GET /**"), hostLine(t, "b.example.org GET /**"), hostLine(t, "c.example.org GET /**")
	b2 := hostLine(t, "b.example.org POST /x")
	added, held, removed := HostReach([]HostAllow{a, b}, []HostAllow{b2, a, c})
	if len(added) != 2 || added[0].Host != b.Host || added[1].Host != c.Host || len(held) != 1 || held[0].Host != a.Host || len(removed) != 0 {
		t.Errorf("added %v, held %v, removed %v, want b and c added with b's other request, a held", added, held, removed)
	}
	if _, _, removed := HostReach([]HostAllow{a, b}, []HostAllow{a}); len(removed) != 1 || removed[0] != b.Host {
		t.Errorf("removed %v, want b", removed)
	}
}
