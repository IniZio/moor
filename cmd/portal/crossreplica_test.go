package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/task"
)

// sweepDelay is the longest a line to a kept done task waits for the replica that holds its link, in this rig whose
// link ticks every 50 ms: the live tick of 2 s.
const sweepDelay = 2 * time.Second

// crossRig is the live service's shape: replica a holds the machine's link, replica b holds none, on one database.
type crossRig struct {
	*roadRig
	// bHook is replica b's GitHub webhook, and bSlack its Slack reader, which reads as a member of this workspace.
	bHook   githubtest.Hook
	bSlack  *inbound.Service
	bURL    string
	threads int
}

func newCrossRig(t *testing.T, opts ...func(*config)) *crossRig {
	t.Helper()
	r := newRoadRig(t, opts...)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	cfg := r.cfg
	cfg.publicURL, cfg.internalURL = "http://"+addr, "http://"+addr
	b, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.close)
	srv := &http.Server{Handler: b.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	r.m.run(t, r.rep.addr)
	return &crossRig{roadRig: r, bURL: "http://" + addr, bHook: githubtest.Hook{URL: "http://" + addr + "/hooks/github", Secret: hookSecret}, bSlack: slackOn(t, cfg)}
}

// slackOn is the Slack reader of a replica that holds no machine's link, wired as the portal wires its own.
func slackOn(t *testing.T, cfg config) *inbound.Service {
	t.Helper()
	db, err := store.Open(context.Background(), cfg.database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	taskCfg := task.Config{KeepWindow: cfg.keepWindow}
	ctl := machine.NewControl(machine.ControlConfig{Store: db, Tasks: task.New(db, systemClock{}, taskCfg), Clock: systemClock{}, Holder: "replica-b"})
	hands := conversation.New(conversation.Deps{Tasks: db, Newer: db, Lines: terms{ctl}})
	return inbound.New(inbound.Deps{
		Store: txStore{db}, Numbers: db, Clock: systemClock{}, Config: taskCfg, Said: saidStore{db}, Known: knownBySignIn(signInOIDC),
		Hands: hands, Threads: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

// saidAs reads each kept Slack delivery as Mei's line in the thread ref, its text kept as the delivery's body.
type saidAs struct{ ref string }

func (s saidAs) Read(_ context.Context, ev domain.InboundEvent) (domain.Inbound, error) {
	said := domain.Said{Thread: s.ref, Ref: s.ref + "/" + ev.DeliveryID, By: "mei@example.com", Who: slackMei, Name: "Mei"}
	if err := json.Unmarshal(ev.Body, &said.Text); err != nil {
		return domain.Inbound{}, err //nolint:wrapcheck // a test reader
	}
	return domain.Inbound{Source: slack.Source, DeliveryID: ev.DeliveryID, Event: "app_mention", Said: &said}, nil
}

// slackThread opens a Slack thread that task id holds, and gives its ref.
func (c *crossRig) slackThread(id domain.TaskID) string {
	c.t.Helper()
	c.threads++
	ref := "T0/C0SHOP/" + strconv.Itoa(c.threads)
	_, db := c.tasks()
	k := domain.ThreadKey{Surface: string(slack.Source), Ref: ref}
	ctx := context.Background()
	if _, err := db.OpenThread(ctx, k, domain.Thread{StartedBy: "mia@example.com", Line: &domain.MessageData{Role: domain.RolePerson, Text: "start"}}, time.Now()); err != nil {
		c.t.Fatal(err)
	}
	if _, err := db.StartThread(ctx, k, id); err != nil {
		c.t.Fatal(err)
	}
	return ref
}

// sayOnSlack writes each text in the task's Slack thread through replica b, the given time apart, each read at once.
func (c *crossRig) sayOnSlack(id domain.TaskID, apart time.Duration, texts ...string) {
	c.t.Helper()
	ref := c.slackThread(id)
	for i, text := range texts {
		if i > 0 {
			time.Sleep(apart)
		}
		ev := domain.InboundEvent{Source: slack.Source, DeliveryID: "Ev" + strconv.Itoa(c.threads) + "-" + strconv.Itoa(i)}
		ev.Body, _ = json.Marshal(text)
		if err := c.bSlack.Keep(context.Background(), ev); err != nil {
			c.t.Fatal(err)
		}
		c.bSlack.ReadKept(context.Background(), slack.Source, saidAs{ref: ref})
	}
}

// mentionAt comments text on a pull request whose thread the task holds, delivered to hook.
func (c *crossRig) mentionAt(hook githubtest.Hook, id domain.TaskID, text string) {
	c.t.Helper()
	saved := c.hook
	c.hook = hook
	defer func() { c.hook = saved }()
	if refused := mentionedOnGitHub(c.roadRig, id, text); refused {
		c.t.Fatalf("the mention %q was refused", text)
	}
}

// keptDone is a task that ran on the machine and is done, its containers kept.
func (c *crossRig) keptDone(prompt string) (domain.TaskID, int64) {
	c.t.Helper()
	id := c.running(prompt)
	c.do(endTask(id)).has(c.t, http.StatusOK)
	_, db := c.tasks()
	eventually(c.t, "the task done", stateIs(c.t, db, id, domain.Done))
	return id, c.seq(id)
}

// typed is how many times each text went into a session, in the order the first of each went in.
func (c *crossRig) typed(texts ...string) ([]int, []string) {
	s := c.m.sessions
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := make([]int, len(texts))
	var order []string
	for _, line := range s.typed {
		for i, text := range texts {
			if strings.HasSuffix(line, text) {
				if counts[i] == 0 {
					order = append(order, text)
				}
				counts[i]++
			}
		}
	}
	return counts, order
}

// lines is how many lines went into a session.
func (c *crossRig) lines() int {
	c.m.sessions.mu.Lock()
	defer c.m.sessions.mu.Unlock()
	return len(c.m.sessions.typed)
}

// waitTyped waits up to sweepDelay for every text to go in, and says how long the last took.
func (c *crossRig) waitTyped(texts ...string) time.Duration {
	c.t.Helper()
	start := time.Now()
	for {
		counts, _ := c.typed(texts...)
		if !slices.Contains(counts, 0) {
			return time.Since(start)
		}
		if time.Since(start) > sweepDelay {
			c.t.Fatalf("after %s typed %v of %q, want each once", sweepDelay, counts, texts)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// settledOnce lets the link tick a while longer, then wants each text typed once, in order, and the task run again.
func (c *crossRig) settledOnce(id domain.TaskID, seq int64, texts ...string) {
	c.t.Helper()
	time.Sleep(10 * 50 * time.Millisecond)
	counts, order := c.typed(texts...)
	for i, n := range counts {
		if n != 1 {
			c.t.Errorf("%q typed %d times, want once", texts[i], n)
		}
	}
	if !slices.Equal(order, texts) {
		c.t.Errorf("typed in the order %q, want %q", order, texts)
	}
	_, db := c.tasks()
	eventually(c.t, "the task running again", stateIs(c.t, db, id, domain.Running))
	if got := c.outcome(id, seq, texts[0], false).Moves; len(got) == 0 || got[0] != "done to running" {
		c.t.Errorf("moves %q, want the task done to running", got)
	}
}

// A Slack line read on a replica that does not hold the link of a done task that keeps its containers goes into its
// session through the replica that does, once, and runs the task again.
func TestASlackLineToAKeptDoneTaskWhoseLinkIsOnTheOtherReplicaIsTypedOnce(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t)
	id, seq := c.keptDone("Fix the footer")
	c.sayOnSlack(id, 0, "also the header")
	t.Logf("typed after %s", c.waitTyped("also the header"))
	c.settledOnce(id, seq, "also the header")
}

// A GitHub mention takes the same road as a Slack line.
func TestAGitHubMentionToAKeptDoneTaskWhoseLinkIsOnTheOtherReplicaIsTypedOnce(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t)
	id, seq := c.keptDone("Fix the footer")
	c.mentionAt(c.bHook, id, "also the header")
	t.Logf("typed after %s", c.waitTyped("also the header"))
	c.settledOnce(id, seq, "also the header")
}

// A line the link's own replica reads is typed there at once, and the link's sweep does not type it again.
func TestALineTheLinkHolderReadsIsTypedOnce(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t)
	id, seq := c.keptDone("Fix the footer")
	c.mentionAt(c.hook, id, "also the header")
	c.waitTyped("also the header")
	c.settledOnce(id, seq, "also the header")
}

// Two Slack lines a moment apart, read where the link is not, both go in once, in the order they were written. The link
// ticks every 700 ms here, so one sweep finds both.
func TestTwoSlackLinesWithTheLinkElsewhereAreBothTypedOnceInOrder(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t, func(c *config) { c.linkTick = 700 * time.Millisecond })
	id, seq := c.keptDone("Fix the footer")
	c.sayOnSlack(id, 100*time.Millisecond, "also the header", "and the logo")
	c.waitTyped("also the header", "and the logo")
	c.settledOnce(id, seq, "also the header", "and the logo")
}

// A done task that keeps its containers and was told nothing stays done: the sweep types nothing into it.
func TestTheSweepLeavesAKeptDoneTaskWithNoLineAlone(t *testing.T) {
	t.Parallel()
	c := newCrossRig(t)
	id, seq := c.keptDone("Fix the footer")
	before := c.lines()
	time.Sleep(20 * 50 * time.Millisecond)
	if got := c.outcome(id, seq, "", false).Moves; len(got) != 0 {
		t.Errorf("moves %q, want none", got)
	}
	if after := c.lines(); after != before {
		t.Errorf("%d lines typed, want %d", after, before)
	}
}
