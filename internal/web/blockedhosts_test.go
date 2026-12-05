package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func blockedHostsList(n int) []domain.BlockedRequest {
	var out []domain.BlockedRequest
	for i := range n {
		out = append(out, domain.BlockedRequest{
			ID: domain.BlockedID(i + 1), Proxy: domain.BoxProxy, Host: fmt.Sprintf("host-%d.example.com", i), Port: 443, Method: "GET", Path: "/x",
			Reason: domain.DenyHost, Entry: "GET /x", Count: i + 1, FirstAt: start.Add(time.Duration(i) * time.Minute), LastAt: start.Add(time.Duration(i+3) * time.Minute),
		})
	}
	return out
}

func TestTheBlockedSectionLeadsWithTheHostCountAndShowsTheFirstEightGroups(t *testing.T) {
	for _, tt := range []struct {
		n           int
		lead        string
		shown, fold int
	}{
		{n: 1, lead: "1 host was refused by the network policy", shown: 1},
		{n: 8, lead: "8 hosts were refused by the network policy", shown: 8},
		{n: 39, lead: "39 hosts were refused by the network policy", shown: 8, fold: 31},
	} {
		v := blockedOf(blockedHostsList(tt.n), false)
		if v.Lead != tt.lead || len(v.Hosts) != tt.shown || len(v.More) != tt.fold {
			t.Errorf("%d hosts: lead %q, %d shown, %d folded", tt.n, v.Lead, len(v.Hosts), len(v.More))
		}
	}
}

func TestTheBlockedSectionDrawsGroupsWithAnExpandableEntryListAndALinkToSettings(t *testing.T) {
	v := runView{Blocked: blockedOf(blockedHostsList(10), false)}
	var out strings.Builder
	if err := blockedBox(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{
		"10 hosts were refused by the network policy",
		`<a class="lnk" href="/settings">Settings</a>`,
		"host-0.example.com", "1 request", "GET", "host not allowed",
		"and 2 more hosts",
		"10 blocked requests",
		"host-9.example.com GET /x",
		">Allow ▾</button>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the section lacks %q:\n%s", want, html)
		}
	}
	if first, more := strings.Index(html, "host-0.example.com"), strings.Index(html, "and 2 more hosts"); first < 0 || more < first {
		t.Errorf("the folded hosts are not after the shown ones")
	}
}

func TestTheTaskJSONCarriesTheGroupedHostsBesideTheEntries(t *testing.T) {
	list := blockedHostsList(2)
	list[1].Host, list[1].Port = "host-0.example.com", 8080
	raw, err := json.Marshal(jsonBlockedHostsOf(list))
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Name     string   `json:"name"`
		Host     string   `json:"host"`
		Port     int      `json:"port"`
		Requests int      `json:"requests"`
		Methods  []string `json:"methods"`
		Reason   string   `json:"reason"`
		Entries  []int64  `json:"entries"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "host-0.example.com" || got[1].Name != "host-0.example.com:8080" || got[1].Port != 8080 || got[1].Requests != 2 ||
		got[0].Reason != "host not allowed" || len(got[0].Methods) != 1 || got[0].Methods[0] != "GET" || len(got[1].Entries) != 1 || got[1].Entries[0] != 2 {
		t.Fatalf("blocked_hosts %s", raw)
	}
	if empty, _ := json.Marshal(jsonBlockedHostsOf(nil)); string(empty) != "[]" {
		t.Errorf("no blocked requests give %s, want []", empty)
	}
}
