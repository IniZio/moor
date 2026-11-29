package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestBlockedRequestsGroupByHostInTheOrderTheyWereFirstSeen(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 11, 29, 10, m, 0, 0, time.UTC) }
	row := func(host string, port int, method domain.Method, reason domain.DenyReason, rule string, count, first, last int) domain.BlockedRequest {
		return domain.BlockedRequest{Proxy: domain.BoxProxy, Host: host, Port: port, Method: method, Reason: reason, Rule: rule, Count: count, FirstAt: at(first), LastAt: at(last)}
	}
	tests := []struct {
		name string
		in   []domain.BlockedRequest
		want []domain.BlockedHost
	}{
		{name: "nothing blocked has no groups"},
		{
			name: "one host sums its requests and keeps each method once",
			in: []domain.BlockedRequest{
				row("fonts.example.com", 443, "GET", domain.DenyHost, "", 5, 2, 9),
				row("fonts.example.com", 443, "GET", domain.DenyHost, "", 2, 1, 4),
				row("fonts.example.com", 443, "POST", domain.DenyHost, "", 1, 3, 3),
			},
			want: []domain.BlockedHost{{Host: "fonts.example.com", Port: 443, Requests: 8, Methods: []domain.Method{"GET", "POST"}, Reason: "host not allowed", FirstAt: at(1), LastAt: at(9)}},
		},
		{
			name: "a host on another port is its own group",
			in: []domain.BlockedRequest{
				row("api.example.com", 443, "CONNECT", domain.DenyHost, "", 1, 1, 1),
				row("api.example.com", 8080, "GET", domain.DenyHost, "", 1, 2, 2),
			},
			want: []domain.BlockedHost{
				{Host: "api.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"CONNECT"}, Reason: "host not allowed", FirstAt: at(1), LastAt: at(1)},
				{Host: "api.example.com", Port: 8080, Requests: 1, Methods: []domain.Method{"GET"}, Reason: "host not allowed", FirstAt: at(2), LastAt: at(2)},
			},
		},
		{
			name: "groups come in the order their host was first refused, whatever order the rows are in",
			in: []domain.BlockedRequest{
				row("late.example.com", 443, "GET", domain.DenyHost, "", 100, 7, 8),
				row("early.example.com", 443, "GET", domain.DenyRequest, "shop", 1, 1, 6),
			},
			want: []domain.BlockedHost{
				{Host: "early.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"GET"}, Reason: "request not allowed under rule shop", FirstAt: at(1), LastAt: at(6)},
				{Host: "late.example.com", Port: 443, Requests: 100, Methods: []domain.Method{"GET"}, Reason: "host not allowed", FirstAt: at(7), LastAt: at(8)},
			},
		},
		{
			name: "two reasons on one host are both said, the first seen first",
			in: []domain.BlockedRequest{
				row("api.example.com", 443, "POST", domain.DenyRequest, "shop", 1, 5, 5),
				row("api.example.com", 443, "GET", domain.DenyHost, "", 1, 2, 2),
			},
			want: []domain.BlockedHost{{Host: "api.example.com", Port: 443, Requests: 2, Methods: []domain.Method{"GET", "POST"}, Reason: "host not allowed; request not allowed under rule shop", FirstAt: at(2), LastAt: at(5)}},
		},
		{
			name: "every reason has plain words",
			in: []domain.BlockedRequest{
				row("a.example.com", 443, "GET", domain.DenyAsk, "shop", 1, 1, 1),
				row("b.example.com", 443, "POST", domain.DenyGraphQL, "shop", 1, 2, 2),
				row("c.example.com", 443, "PUT", domain.DenyMerge, "", 1, 3, 3),
				row("d.example.com", 443, "POST", domain.DenyPush, "", 1, 4, 4),
			},
			want: []domain.BlockedHost{
				{Host: "a.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"GET"}, Reason: "request needs approval under rule shop", FirstAt: at(1), LastAt: at(1)},
				{Host: "b.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"POST"}, Reason: "GraphQL request not allowed under rule shop", FirstAt: at(2), LastAt: at(2)},
				{Host: "c.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"PUT"}, Reason: "merging is never allowed", FirstAt: at(3), LastAt: at(3)},
				{Host: "d.example.com", Port: 443, Requests: 1, Methods: []domain.Method{"POST"}, Reason: "push not allowed", FirstAt: at(4), LastAt: at(4)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := domain.BlockedHosts(tt.in)
			for i := range got {
				got[i].Entries = nil
			}
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("groups\n got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestAGroupKeepsItsEntriesAndNamesItsPortOnlyWhenItIsNot443(t *testing.T) {
	list := []domain.BlockedRequest{
		{ID: 1, Host: "a.example.com", Port: 443, Method: "GET", Count: 1},
		{ID: 2, Host: "a.example.com", Port: 443, Method: "POST", Count: 1},
		{ID: 3, Host: "a.example.com", Port: 80, Method: "GET", Count: 1},
	}
	got := domain.BlockedHosts(list)
	if len(got) != 2 || len(got[0].Entries) != 2 || got[0].Entries[1].ID != 2 || len(got[1].Entries) != 1 {
		t.Fatalf("groups %+v", got)
	}
	if got[0].Name() != "a.example.com" || got[1].Name() != "a.example.com:80" {
		t.Errorf("names %q and %q", got[0].Name(), got[1].Name())
	}
}

func TestTheNamesOfRefusedHostsAreTheFirstFewAndTheCountOfTheRest(t *testing.T) {
	hosts := func(n int) []domain.BlockedHost {
		var out []domain.BlockedHost
		for i := range n {
			out = append(out, domain.BlockedHost{Host: string(rune('a'+i)) + ".example.com", Port: 443})
		}
		return out
	}
	for _, tt := range []struct {
		n, show  int
		wantMore int
		want     []string
	}{
		{n: 0, show: 3},
		{n: 2, show: 3, want: []string{"a.example.com", "b.example.com"}},
		{n: 3, show: 3, want: []string{"a.example.com", "b.example.com", "c.example.com"}},
		{n: 7, show: 3, wantMore: 4, want: []string{"a.example.com", "b.example.com", "c.example.com"}},
	} {
		names, more := domain.BlockedHostNames(hosts(tt.n), tt.show)
		if !reflect.DeepEqual(names, tt.want) || more != tt.wantMore {
			t.Errorf("%d hosts: names %v and %d more, want %v and %d", tt.n, names, more, tt.want, tt.wantMore)
		}
	}
}
