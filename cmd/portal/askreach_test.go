package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/taskspec"
)

// boxProxy runs task id's Box proxy against this portal, polling as the Box's does, and gives the client the task's
// agent sends its requests through. It reads no policy until the first poll answers.
func (a *app) boxProxy(id string) *http.Client {
	a.t.Helper()
	c, _ := a.proxyOf(id, domain.BoxProxy)
	return c
}

// policyReads counts the policy reads a proxy's portal answered.
type policyReads struct {
	n     atomic.Int64
	ended chan struct{}
}

func (p *policyReads) serve(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		if !strings.HasPrefix(r.URL.Path, "/internal/policy/") {
			return
		}
		p.n.Add(1)
		select {
		case p.ended <- struct{}{}:
		default:
		}
	})
}

// anew waits until the proxy has read the policy anew: two whole reads end after it begins, so the second began after.
func (p *policyReads) anew(t *testing.T) {
	t.Helper()
	for want := p.n.Load() + 2; p.n.Load() < want; {
		select {
		case <-p.ended:
		case <-time.After(10 * time.Second):
			t.Fatal("the proxy read no policy in 10 s")
		}
	}
}

// proxyOf is boxProxy for task id's proxy of kind, and a wait until that proxy has read the policy anew.
func (a *app) proxyOf(id string, kind domain.ProxyKind) (*http.Client, func()) {
	a.t.Helper()
	reads := &policyReads{ended: make(chan struct{}, 1)}
	portal := httptest.NewServer(reads.serve(a.handler))
	ca, _, err := proxy.NewCA(time.Now())
	if err != nil {
		a.t.Fatal(err)
	}
	tok := newTokens(a.key).mint(domain.TaskID(id), kind)
	p := proxy.New(proxy.Config{Portal: portal.URL, Task: id, Token: tok, Pass: "pw", Poll: 100 * time.Millisecond, CA: ca})
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { p.Run(ctx); close(ran) }()
	srv := httptest.NewServer(p)
	a.t.Cleanup(func() { cancel(); srv.Close(); <-ran; portal.Close() })
	select {
	case <-p.Ready():
	case <-time.After(10 * time.Second):
		a.t.Fatal("the proxy read no policy")
	}
	u, _ := url.Parse(srv.URL)
	u.User = url.UserPassword("x", "pw")
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u)}}, func() { reads.anew(a.t) }
}

// reaches asks for target through the proxy client and says whether the upstream answered it.
func reaches(t *testing.T, c *http.Client, target string) bool {
	t.Helper()
	resp, err := c.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// upstreamHost is a plain server that answers every request, and its host:port as a task spec lists it.
func upstreamHost(t *testing.T) string {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(up.Close)
	return "localhost:" + strings.Split(strings.TrimPrefix(up.URL, "http://"), ":")[1]
}

func withHosts(text, host string) string {
	return strings.Replace(text, "permissions:\n", "permissions:\n  hosts: [\""+host+"\"]\n", 1)
}

// answerOf is the sentence the task's agent is typed once ask is answered.
func (a *app) answerOf(id string, ask int64) string {
	a.t.Helper()
	got := a.storedAsk(id, ask)
	if !owed(got.Delivery) {
		a.t.Fatalf("delivery %q, want the answer owed to the agent", got.Delivery)
	}
	return got.AnswerLine()
}

// The run that asked is told what it reaches, and the proxy lets the request through in the second or two the sentence
// names: before the Apply it refuses, and the refusal's reason is the missing host.
func TestAnAppliedHostProposalTellsTheAgentWhichHostItReachesAndWhenTheProxyLetsItIn(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	host := upstreamHost(t)
	client := a.boxProxy("61")
	if reaches(t, client, "http://"+host+"/news") {
		t.Fatalf("the proxy let %s through before any Apply", host)
	}
	a.refusalKept("61")
	if text, isErr := a.propose("61", map[string]any{"why": "Read the news", "task_spec": withHosts(v1, host)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	if v, err := a.store().LatestTaskSpec(context.Background(), "task/61"); err != nil || v.N != 1 {
		t.Fatalf("task/61 is v%d (%v) after the proposal, want v1: a proposal saves nothing until a person applies it", v.N, err)
	}
	ask := a.taskSpecAsks("61")[0]
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	want := fmt.Sprintf("moor answer to ask %d: Applied: v2 of this task's stored prompt is saved, and this run can now reach %s: GET|HEAD /**. "+
		"Retry the request in a second or two, once moor reads the change.", ask.ID, host)
	if got := a.answerOf("61", ask.ID); got != want {
		t.Fatalf("typed %q, want %q", got, want)
	}
	applied := time.Now()
	for !reaches(t, client, "http://"+host+"/news") {
		if time.Since(applied) > domain.PolicyPoll+3*time.Second {
			t.Fatalf("the proxy still refuses %s %s after the Apply, the sentence said a second or two", host, time.Since(applied))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The fault of 27 Dec: a person allowed the host in the task's stored prompt (v2), the agent proposed the same host with a
// prompt change over v2, and the Apply (v3) was typed "No change to access." although the run reached the host.
func TestAnApplyOverAVersionThatAlreadyHoldsTheHostSaysTheRunReachesItAndNeverNoChange(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	v1 := a.startOwn("61")
	a.report(tk, "61", `{"task":"61","host":"`+advisoryHost+`","port":443,"method":"GET","path":"/x","entry":"GET /x","reason":"host_not_allowed"}`)
	read := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	w := domain.TaskSpecWrite{File: "task/61", Base: 1, Text: withHosts(v1, advisoryHost), By: "Mia"}
	if _, err := a.service().ApplySpec(context.Background(), "61", w, read, domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	v2, err := a.store().LatestTaskSpec(context.Background(), "task/61")
	if err != nil || v2.N != 2 || strings.Contains(v1, advisoryHost) || !strings.Contains(v2.Text, advisoryHost) {
		t.Fatalf("task/61 is v%d (%v), want v2 with %s", v2.N, err, advisoryHost)
	}
	if got := a.loadTask("61").SpecVersion; got != 2 {
		t.Fatalf("the Allow left task 61 at spec v%d, want v2", got)
	}
	text := strings.Replace(strings.Replace(v2.Text, "  Look around\n", "  Look around, then read the advisories\n", 1), "name: \"Look around\"", "name: \"Advisories\"", 1)
	if text == v2.Text {
		t.Fatalf("no prompt line to change in %q", v2.Text)
	}
	if reply, isErr := a.propose("61", map[string]any{"why": "Read the advisories", "task_spec": text}); isErr {
		t.Fatalf("the proposal was refused: %s", reply)
	}
	ask := a.taskSpecAsks("61")[0]
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	want := fmt.Sprintf("moor answer to ask %d: Applied: v3 of this task's stored prompt is saved, and this run could already reach %s: GET|HEAD /**. "+
		"Its other changes reach later runs only. Retry the request.", ask.ID, advisoryHost)
	if got := a.answerOf("61", ask.ID); got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
}

// A saved task's change that is not about permissions reaches the tasks that start later, and says so with what to do.
func TestAnApplyOfASavedTasksPromptChangeToldToARunningTaskReachesLaterRunsOnly(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	run := seeded("45", 5, domain.Running, "Kim")
	run.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	a.runsFromSavedEvidence(run)
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	newer := strings.Replace(evidenceSpec, "Show evidence for", "Show the evidence for", 1)
	if reply, isErr := a.propose("45", map[string]any{"why": "Say it plainly", "task_spec": newer}); isErr {
		t.Fatalf("the proposal was refused: %s", reply)
	}
	ask := a.taskSpecAsks("45")[0]
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	want := fmt.Sprintf("moor answer to ask %d: Applied: v2 of saved task %s is saved. It changes no access for this run. "+
		"Later runs get it, this run does not. To change this run's access, propose a permissions line.", ask.ID, savedEvidence)
	if got := a.answerOf("45", ask.ID); got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
}

// Text that no longer parses is refused where it is applied, with the parser's reason, and the agent is typed nothing
// that says it was applied.
func TestAnApplyOfTextThatNoLongerParsesIsRefusedWithItsReasonAndTypesNothingApplied(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.startOwn("61")
	got, err := a.store().AddAsk(context.Background(), domain.Ask{
		Task: "61", Key: "broken", Kind: domain.AskPropose, Text: "Read the news",
		Spec: &domain.SpecChange{File: "task/61", Base: 1, Text: "name: [unclosed\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.answerAsk("61", got.ID, "Apply").has(t, http.StatusConflict, "the proposed text no longer reads")
	if after := a.storedAsk("61", got.ID); after.Answered || strings.Contains(after.AnswerLine(), "Applied") {
		t.Errorf("ask %+v was answered, want it left open with nothing typed", after)
	}
	if v, err := a.store().LatestTaskSpec(context.Background(), "task/61"); err != nil || v.N != 1 {
		t.Errorf("task/61 is v%d (%v), want v1", v.N, err)
	}
}

// A change the portal cannot describe is said so to the agent, with the reason, and never typed as no change.
func TestAChangeThatCannotBeDescribedIsTypedWithItsReasonAndNeverAsNoChange(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	asks := asks{db: a.store(), taskSpecs: taskspec.New(a.store(), taskSpecParser{}, systemClock{})}
	running := a.loadTask("61")
	for name, c := range map[string]struct {
		change domain.SpecChange
		reason string
	}{
		"text that does not read":           {domain.SpecChange{File: "task/61", Base: 1, Text: "name: [unclosed\n"}, "line 1"},
		"a base version that is not stored": {domain.SpecChange{File: "task/61", Base: 9, Text: withHosts(v1, advisoryHost)}, "9"},
	} {
		after, _ := asks.reachOf(context.Background(), running, c.change)
		reach := after(context.Background())
		line := domain.Ask{Spec: &c.change}.Decided(domain.ApplyAnswer, 2, reach)
		if !strings.Contains(reach.Unread, c.reason) || !strings.Contains(line, "could not be read (") || strings.Contains(line, "No change to access") {
			t.Errorf("%s: unread %q, typed %q, want the reason said and no change never typed", name, reach.Unread, line)
		}
	}
}
