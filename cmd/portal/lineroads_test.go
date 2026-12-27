package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// roadRig is a portal that takes GitHub mentions, with a machine whose sessions take the lines typed to its tasks.
type roadRig struct {
	*hookRig
	hook githubtest.Hook
	rep  *replica
	m    *machineRig
	// pulls numbers the pull request each mentioned task opened.
	pulls int
}

func newRoadRig(t *testing.T, opts ...func(*config)) *roadRig {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	r := newHookRig(t, defaultHome(), append([]func(*config){func(c *config) {
		c.publicURL, c.linkTick, c.keepWindow = "http://"+addr, 50*time.Millisecond, time.Hour
		c.internalURL, c.internalSecret = "http://"+addr, peerSecret
	}}, opts...)...)
	r.fake.SetApp("moor-app", "Moor App")
	r.fake.SetPermission("example-org/shop-web", "kai", "write")
	srv := &http.Server{Handler: r.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	rep := &replica{app: r.app, addr: addr, srv: srv}
	m := enrol(t, rep, "host-a")
	m.slots = 16
	return &roadRig{hookRig: r, hook: githubtest.Hook{URL: "http://" + addr + "/hooks/github", Secret: hookSecret}, rep: rep, m: m, pulls: 100}
}

// heard is what came of a line said to a task: refused, typed into its session, and the state moves after it.
type heard struct {
	Refused bool
	Typed   bool
	Moves   []string
}

// road says text to a task as a person on one surface, and tells whether the task refused it.
type road func(r *roadRig, id domain.TaskID, text string) bool

// typedInPortal is Mia's line typed in the portal's message box.
func typedInPortal(r *roadRig, id domain.TaskID, text string) bool {
	got := r.do(messageFrom("Mia", id, text))
	return got.code != http.StatusOK && got.code != http.StatusNoContent
}

// mentionedOnGitHub is kai's comment on the pull request whose thread the task holds, as the Slack line in a task's
// thread is: both reach the task through the inbound service.
func mentionedOnGitHub(r *roadRig, id domain.TaskID, text string) bool {
	r.pulls++
	ctx := context.Background()
	_, db := r.tasks()
	k := domain.Comment{Repo: shopWeb, Number: r.pulls}.ThreadKey(github.Source)
	if _, err := db.OpenThread(ctx, k, domain.Thread{StartedBy: "Mia", Line: &domain.MessageData{Role: domain.RolePerson, Text: text}}, time.Now()); err != nil {
		r.t.Fatal(err)
	}
	if _, err := db.StartThread(ctx, k, id); err != nil {
		r.t.Fatal(err)
	}
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: r.pulls, Title: "Change " + text, Author: "ana", SHA: "5f0e2b19c4d7", Branch: "b" + strconv.Itoa(r.pulls)})
	delivery := "line-" + strconv.Itoa(r.pulls)
	sendAll(r.t, r.fake, githubtest.CommentEvent{Repo: "example-org/shop-web", Number: r.pulls, Commenter: "kai", Body: "@moor-app " + text, DeliveryID: delivery}, r.hook)
	ev, err := r.stored(delivery)
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.HasPrefix(ev.Outcome, "not passed")
}

// outcome is what came of text said to id, its state rows read after seq.
func (r *roadRig) outcome(id domain.TaskID, seq int64, text string, refused bool) heard {
	r.t.Helper()
	screen, _ := r.m.sessions.Screen(context.Background(), "", 0)
	_, db := r.tasks()
	rows, err := db.EventsAfter(context.Background(), id, seq, 500)
	if err != nil {
		r.t.Fatal(err)
	}
	h := heard{Refused: refused, Typed: strings.Contains(screen, text)}
	for _, row := range rows {
		var d domain.StateData
		if row.Kind == domain.KindState && json.Unmarshal(row.Data, &d) == nil {
			h.Moves = append(h.Moves, d.From+" to "+d.To)
		}
	}
	return h
}

func (r *roadRig) running(prompt string) domain.TaskID {
	r.t.Helper()
	id := r.startTask(prompt)
	_, db := r.tasks()
	eventually(r.t, "the task running", stateIs(r.t, db, id, domain.Running))
	eventually(r.t, "the prompt typed", func() bool { return len(notesOf(r.t, r.rep, id, domain.PhasePrompt)) > 0 })
	return id
}

func (r *roadRig) seq(id domain.TaskID) int64 {
	r.t.Helper()
	_, db := r.tasks()
	got, err := db.Load(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return got.LastSeq
}

// lineRow is one state a line finds its task in: how the task gets there, and what the line comes to.
type lineRow struct {
	state string
	make  func(r *roadRig, n int) domain.TaskID
	want  heard
	// seeded rows are saved before the machine runs, which would take a seeded task while it is still queued.
	seeded bool
}

var lineRows = []lineRow{
	{"running", func(r *roadRig, n int) domain.TaskID { return r.running("Fix the checkout " + strconv.Itoa(n)) }, heard{Typed: true}, false},
	{"waiting", func(r *roadRig, n int) domain.TaskID {
		id := r.running("Fix the cart " + strconv.Itoa(n))
		tasks, _ := r.tasks()
		if _, err := tasks.Asked(context.Background(), id); err != nil {
			r.t.Fatal(err)
		}
		return id
	}, heard{Typed: true}, false},
	{"done kept", func(r *roadRig, n int) domain.TaskID {
		id := r.running("Fix the footer " + strconv.Itoa(n))
		r.do(endTask(id)).has(r.t, http.StatusOK)
		_, db := r.tasks()
		eventually(r.t, "the task done", stateIs(r.t, db, id, domain.Done))
		return id
	}, heard{Typed: true, Moves: []string{"done to running"}}, false},
	{"done released", seededAs(domain.Done, 48*time.Hour), heard{Typed: true, Moves: []string{"done to queued", "queued to starting", "starting to running"}}, true},
	{"failed", seededAs(domain.Failed, time.Minute), heard{Refused: true}, true},
	{"cancelled", seededAs(domain.Cancelled, time.Minute), heard{Refused: true}, true},
}

// seededAs saves a task that ran and reached state ago, keeping its containers for a day after it ended.
func seededAs(state domain.State, ago time.Duration) func(r *roadRig, n int) domain.TaskID {
	return func(r *roadRig, n int) domain.TaskID {
		id := "90" + strconv.Itoa(n)
		r.seedEnded(id, state, ago)
		return domain.TaskID(id)
	}
}

// namedRoad is a road and the surface it comes from.
type namedRoad struct {
	name string
	say  road
}

var roads = []namedRoad{{"portal", typedInPortal}, {"github", mentionedOnGitHub}}

// said is a line said to a task on one road: the task, its newest row before the line, the text and whether it refused.
type said struct {
	id   domain.TaskID
	seq  int64
	text string
	ref  bool
}

// A line said to a task comes to the same thing whatever surface it was written on, in every state the task can be in.
// The portal's message box and a mention from outside take one road; only who wrote it differs.
func TestALineComesToTheSameInThePortalAndFromOutsideInEveryState(t *testing.T) {
	t.Parallel()
	r := newRoadRig(t)
	r.queuedHolds()
	ids := map[string]domain.TaskID{}
	r.makeRows(ids, true)
	r.m.run(t, r.rep.addr)
	r.makeRows(ids, false)
	sent := map[string]said{}
	for key, id := range ids {
		text := "line for " + key
		seq := r.seq(id)
		sent[key] = said{id: id, seq: seq, text: text, ref: roadOf(key)(r, id, text)}
	}
	got := func(row lineRow, rd string) heard {
		s := sent[row.state+"/"+rd]
		return r.outcome(s.id, s.seq, s.text, s.ref)
	}
	settled := func() bool {
		return !slices.ContainsFunc(lineRows, func(row lineRow) bool {
			return !sameHeard(got(row, "portal"), row.want) || !sameHeard(got(row, "github"), row.want)
		})
	}
	for deadline := time.Now().Add(20 * time.Second); !settled() && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	for _, row := range lineRows {
		portal, outside := got(row, "portal"), got(row, "github")
		t.Logf("%-14s portal %+v github %+v", row.state, portal, outside)
		if !sameHeard(portal, outside) || !sameHeard(portal, row.want) {
			t.Errorf("%s: portal %+v, github %+v, want both %+v", row.state, portal, outside, row.want)
		}
	}
}

// queuedHolds says a line on each road to a task queued while no machine runs, which holds it for the start.
func (r *roadRig) queuedHolds() {
	r.t.Helper()
	for i, rd := range roads {
		id := r.startTask("Fix the search " + strconv.Itoa(i))
		text := "line for queued by " + rd.name
		if h := r.outcome(id, r.seq(id), text, rd.say(r, id, text)); !sameHeard(h, heard{}) {
			r.t.Errorf("queued by %s: %+v, want held for the start", rd.name, h)
		}
	}
}

// makeRows brings a task into each row's state for each road, the seeded rows or the others, keyed state/road.
func (r *roadRig) makeRows(ids map[string]domain.TaskID, seeded bool) {
	for i, row := range lineRows {
		for j, rd := range roads {
			if row.seeded == seeded {
				ids[row.state+"/"+rd.name] = row.make(r, i*len(roads)+j)
			}
		}
	}
}

// roadOf is the road a key of makeRows names after its slash.
func roadOf(key string) road {
	_, name, _ := strings.Cut(key, "/")
	i := slices.IndexFunc(roads, func(rd namedRoad) bool { return rd.name == name })
	return roads[i].say
}

func sameHeard(a, b heard) bool {
	return a.Refused == b.Refused && a.Typed == b.Typed && slices.Equal(a.Moves, b.Moves)
}
