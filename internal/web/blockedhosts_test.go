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

func TestTheBlockedLineCountsTheRequestsAndTheSectionShowsTheFirstEightGroups(t *testing.T) {
	for _, tt := range []struct {
		n           int
		title       string
		shown, fold int
	}{
		{n: 1, title: "1 request was blocked", shown: 1},
		{n: 8, title: "8 requests were blocked", shown: 8},
		{n: 39, title: "39 requests were blocked", shown: 8, fold: 31},
	} {
		v := blockedOf(blockedHostsList(tt.n), blockedSpecTask, nil, false)
		if v.Title != tt.title || len(v.Hosts) != tt.shown || len(v.More) != tt.fold {
			t.Errorf("%d hosts: title %q, %d shown, %d folded", tt.n, v.Title, len(v.Hosts), len(v.More))
		}
	}
}

func TestAHostAnOrgRuleCoversOffersNoRepositoryAndSaysWhere(t *testing.T) {
	list := blockedHostsList(1)
	list[0].Host = "storage.googleapis.com"
	org := orgRuleOf(func(host string, _ int) string {
		if host == "storage.googleapis.com" {
			return "google-storage-buckets"
		}
		return ""
	})
	v := runView{Blocked: blockedOf(list, blockedSpecTask, org, true)}
	var out strings.Builder
	if err := blockedBox(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{"The org rule google-storage-buckets covers storage.googleapis.com; add the path there in Settings", `href="/settings"`, "allow_task_spec"} {
		if !strings.Contains(html, want) {
			t.Errorf("the card lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "allow_repo") {
		t.Errorf("the card offers the repository for a host an org rule covers:\n%s", html)
	}
	if strings.Contains(html, "allow_box") {
		t.Errorf("the card offers the Box for a host an org rule covers:\n%s", html)
	}
	other := runView{Blocked: blockedOf(blockedHostsList(1), blockedSpecTask, org, true)}
	out.Reset()
	_ = blockedBox(other).Render(context.Background(), &out)
	if !strings.Contains(out.String(), "allow_repo") || strings.Contains(out.String(), "The org rule") {
		t.Errorf("a host no org rule covers lost its repository choice or got the line:\n%s", out.String())
	}
}

func TestTheBlockedSectionDrawsOneLineThatOpensTheGroupsWithAnExpandableEntryList(t *testing.T) {
	v := runView{Blocked: blockedOf(blockedHostsList(10), blockedSpecTask, nil, false)}
	var out strings.Builder
	if err := blockedBox(v).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{
		"10 requests were blocked", `id="blocked"`,
		"host-0.example.com", "1 request", "GET", "host not allowed",
		"and 2 more hosts",
		"host-9.example.com GET /x",
		">Allow<svg class=\"os-icon\" aria-hidden=\"true\" data-glyph=\"chevron-down\">",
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

// blockedSpecTask is a task that runs from a saved task, whose blocked rows a repository may not widen.
var blockedSpecTask = domain.Task{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Spec: &domain.Spec{Name: "Dependency check"}}

func TestThisBoxIsOfferedToItsMakerAloneAndSaysItLastsUntilTheBoxIsDeleted(t *testing.T) {
	prompt := domain.Task{Repo: blockedSpecTask.Repo}
	refused, held := blockedHostsList(2)[0], blockedHostsList(2)[1]
	held.Reason = domain.DenyAsk
	labels := func(b domain.BlockedRequest, on domain.Task, maker bool) map[string]string {
		out := map[string]string{}
		for _, c := range choicesOf(b, on, nil, maker) {
			out[c.Action] = c.Label + ": " + c.Says
		}
		return out
	}
	for _, on := range []domain.Task{prompt, blockedSpecTask} {
		if got := labels(refused, on, true)["allow_box"]; got != "This Box: Every read on host-0.example.com, for every task in this Box until it is deleted." {
			t.Errorf("the Box choice reads %q", got)
		}
		if _, ok := labels(refused, on, false)["allow_box"]; ok {
			t.Error("someone who did not make the Box is offered it")
		}
	}
	if got := labels(held, prompt, true); len(got) != 1 || got["allow_task"] != "This task: Only this request, for this task." {
		t.Errorf("a request an ask entry holds offers %v, not one This task", got)
	}
}

func TestASavedTaskChoiceIsOfferedOnlyOnARunOfOneAndSaysEveryTaskFromItGetsIt(t *testing.T) {
	refused := blockedHostsList(1)[0]
	saved := map[string]string{}
	for _, c := range choicesOf(refused, blockedSpecTask, nil, false) {
		saved[c.Action] = c.Label + ": " + c.Says
	}
	if got := saved["allow_task_spec"]; got != "This saved task: Every read on host-0.example.com, for every task from Dependency check. This task gets it now." {
		t.Errorf("a saved task's choice reads %q", got)
	}
	for _, c := range choicesOf(refused, domain.Task{Repo: blockedSpecTask.Repo}, nil, true) {
		if c.Action == "allow_task_spec" {
			t.Error("a task with no saved task is offered a saved task")
		}
	}
}

func TestTheBlockedFoldIsOneLineOpenOnlyWhileTheTaskRuns(t *testing.T) {
	asking := runView{Live: true, Asking: true, Blocked: blockedOf(blockedHostsList(3), blockedSpecTask, nil, false)}
	var asked strings.Builder
	if err := blockedBox(asking).Render(context.Background(), &asked); err != nil || strings.Contains(asked.String(), "mo-blocked\" open>") {
		t.Errorf("open while an ask waits: %v", err)
	}
	for _, live := range []bool{true, false} {
		v := runView{Live: live, Blocked: blockedOf(blockedHostsList(3), blockedSpecTask, nil, false)}
		var out strings.Builder
		if err := blockedBox(v).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		if !strings.Contains(html, "3 requests were blocked · host-0.example.com, host-1.example.com, 1 more") {
			t.Errorf("live %v: the fold's line is missing:\n%s", live, html)
		}
		if open := strings.Contains(html, `<details id="blocked" class="os-conversation-activity mo-blocked" open>`); open != live {
			t.Errorf("live %v: open %v", live, open)
		}
	}
}
