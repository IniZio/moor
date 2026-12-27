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
	get := hn.Allow
	a := proposalOf(OwnSpecDir + "812")
	head := "Applied: v34 of this task's stored prompt is saved"
	for name, c := range map[string]struct {
		reach AppliedReach
		want  string
	}{
		"a host the run did not reach, refused before": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Listed: true, Gained: get, Retry: RetrySoon}}},
			head + ", and this run can now reach hacker-news.firebaseio.com: GET /**. Retry the request in a second or two, once moor reads the change.",
		},
		"a host the run did not reach, never refused": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Listed: true, Gained: get}}},
			head + ", and this run can now reach hacker-news.firebaseio.com: GET /**.",
		},
		"a host it reached already": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Listed: true, Held: get, Retry: RetryNow}}},
			head + ", and this run could already reach hacker-news.firebaseio.com: GET /**. Retry the request.",
		},
		"a grant and a host": {
			AppliedReach{Grants: []string{"Adds read on docs-site"}, Hosts: []HostReach{{Host: hn.Host, Listed: true, Gained: get, Retry: RetrySoon}}},
			head + ", and this run has its access now: Adds read on docs-site. This run can now reach hacker-news.firebaseio.com: GET /**. " +
				"Retry the request in a second or two, once moor reads the change.",
		},
		"a grant the run holds": {
			AppliedReach{Already: []string{"read on docs-site"}, Later: true},
			head + ", and this run already has read on docs-site. Its other changes reach later runs only.",
		},
		"a host dropped that another rule allows": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Kept: true}}},
			head + ", and the saved text no longer lists hacker-news.firebaseio.com, but another rule still lets this run reach it.",
		},
		"a host dropped that nothing allows": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Lost: get}}},
			head + ", and the saved text no longer lists hacker-news.firebaseio.com, so this run can no longer reach it.",
		},
		"a host line narrowed": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Listed: true, Held: []Entry{mustEntry(t, "GET /news")}, Lost: get}}},
			head + ", and this run could already reach hacker-news.firebaseio.com: GET /news. This run can no longer reach hacker-news.firebaseio.com: GET /**.",
		},
		"a host the policy still refuses": {
			AppliedReach{Hosts: []HostReach{{Host: hn.Host, Listed: true, Still: get}}},
			head + ", and this run still cannot reach hacker-news.firebaseio.com: GET /**, so tell the person.",
		},
	} {
		if got := a.Decided(ApplyAnswer, 34, c.reach); got != c.want {
			t.Errorf("%s: typed %q, want %q", name, got, c.want)
		}
	}
}

func TestAnAppliedProposalWithAPromptChangeOrNoAccessChangeSaysWhatTheAgentDoesNext(t *testing.T) {
	get := hostLine(t, "hacker-news.firebaseio.com GET /**")
	a := proposalOf(OwnSpecDir + "812")
	head := "Applied: v34 of this task's stored prompt is saved"
	for name, c := range map[string]struct {
		reach AppliedReach
		want  string
	}{
		"a host and a prompt change": {
			AppliedReach{Hosts: []HostReach{{Host: get.Host, Listed: true, Gained: get.Allow, Retry: RetrySoon}}, Later: true},
			head + ", and this run can now reach hacker-news.firebaseio.com: GET /**. Its other changes reach later runs only. " +
				"Retry the request in a second or two, once moor reads the change.",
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
	}
}

// policyOf is a Judge whose policy before the Apply passes the requests in before and after it those in after, each
// "host METHOD path" and split by " | ".
func policyOf(before, after string) Judge {
	return func(now bool, h HostPort, m Method, path string) bool {
		list := before
		if now {
			list = after
		}
		return strings.Contains(" "+list+" ", " "+h.String()+" "+string(m)+" "+path+" ")
	}
}

func TestReachOfJudgesEachHostByThePolicyBeforeAndAfterNotByTheText(t *testing.T) {
	api := hostLine(t, "api.example.com GET /**")
	news := hostLine(t, "news.example.com GET /**")
	narrow := hostLine(t, "news.example.com GET /news")
	refusedAt := func(h HostAllow, path string) []BlockedRequest {
		return []BlockedRequest{{Host: string(h.Host.Host), Port: h.Host.Port, Method: "GET", Path: path}}
	}
	for name, c := range map[string]struct {
		was, now []HostAllow
		refused  []BlockedRequest
		judge    Judge
		want     HostReach
	}{
		"dropped from the text, still allowed by a rule": {
			[]HostAllow{api},
			nil, nil, policyOf("api.example.com GET /x", "api.example.com GET /x"),
			HostReach{Host: api.Host, Kept: true},
		},
		"dropped and allowed nowhere": {
			[]HostAllow{api},
			nil, refusedAt(api, "/x"), policyOf("api.example.com GET /x", ""),
			HostReach{Host: api.Host, Lost: api.Allow},
		},
		"added and refused before": {
			nil,
			[]HostAllow{news},
			refusedAt(news, "/top"), policyOf("", "news.example.com GET /x | news.example.com GET /top"),
			HostReach{Host: news.Host, Listed: true, Gained: news.Allow, Retry: RetrySoon},
		},
		"held by a row before the text listed it": {
			nil,
			[]HostAllow{news},
			refusedAt(news, "/top"), policyOf("news.example.com GET /x | news.example.com GET /top", "news.example.com GET /x | news.example.com GET /top"),
			HostReach{Host: news.Host, Listed: true, Held: news.Allow, Retry: RetryNow},
		},
		"narrowed": {
			[]HostAllow{news},
			[]HostAllow{narrow},
			refusedAt(news, "/top"), policyOf("news.example.com GET /x | news.example.com GET /news | news.example.com GET /top", "news.example.com GET /news"),
			HostReach{Host: news.Host, Listed: true, Held: narrow.Allow, Lost: news.Allow},
		},
		"listed but refused after": {
			nil,
			[]HostAllow{news},
			nil, policyOf("", ""),
			HostReach{Host: news.Host, Listed: true, Still: news.Allow},
		},
	} {
		got := ReachOf(c.was, c.now, c.refused, Repo{}, c.judge)
		if len(got) != 1 || sentenceOf(got[0]) != sentenceOf(c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func sentenceOf(h HostReach) string { return AppliedReach{Hosts: []HostReach{h}}.said() }
