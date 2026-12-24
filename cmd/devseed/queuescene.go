package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// The queue scene: one machine of three slots whose running task holds two, and three queued tasks. The page of the oldest
// reads "Every machine's slots are taken by" the running one, and the page of the next reads that it is queued behind
// that one. The last holds four slots, so its page reads that the machine is too small for it. The seed holds no other
// machine: its tasks name the runner "build-1" in their notes, but no row of the machines table has that id, so none of
// them reads as linked and idle beside this one.
const queueMachine domain.RunnerID = "queue-1"

const queueSlots = 3

// queueTask is one task of the queue scene: the saved task it runs, its repository, the Boxes it holds, how long ago it
// was started, and whether the machine has taken it.
type queueTask struct {
	spec, repo string
	boxes      int
	ago        time.Duration
	running    bool
}

// queueTasks are the running task A, the older queued task E and the queued task T behind it, then the queued task B of a
// saved task that says four Boxes, more than the machine has slots, in the order they start.
var queueTasks = []queueTask{
	{spec: "Regression check", repo: "example-org/school-web", boxes: 2, ago: 25 * time.Minute, running: true},
	{spec: "Regression check", repo: "example-org/school-web", boxes: 2, ago: 6 * time.Minute},
	{spec: "PR evidence", repo: "example-org/shop-web", boxes: 1, ago: 4 * time.Minute},
	{spec: "Browser sweep", repo: "example-org/shop-web", boxes: 4, ago: 2 * time.Minute},
}

// seedQueue enrols the queue machine and plays its tasks, through the store and the task service. It adds nothing
// when the machine is there.
func seedQueue(ctx context.Context, db *store.Store, now time.Time) error {
	if _, err := db.Machine(ctx, queueMachine); !errors.Is(err, domain.ErrNotFound) {
		return wrap("seeded queue machine", err)
	}
	gen, err := linkQueueMachine(ctx, db, now)
	if err != nil {
		return err
	}
	room := domain.Room{Slots: queueSlots, Free: queueSlots, Proto: wire.Proto}
	for _, q := range queueTasks {
		id, err := db.NextTaskID(ctx)
		if err != nil {
			return fmt.Errorf("task number: %w", err)
		}
		if err := q.play(ctx, db, id, now); err != nil {
			return fmt.Errorf("queue scene %s: %w", id, err)
		}
		if q.running {
			room = room.Claimed(id, q.boxes)
		}
	}
	_, err = db.NoteRoom(ctx, queueMachine, gen, &room)
	return wrap("note the queue machine's room", err)
}

// linkQueueMachine enrols and joins the machine as a runner would, then links it with three slots, and gives the link's
// generation, which the room is stored under. No runner links to the local portal, so nothing refreshes the row: the link
// is heard a century ahead, which State reads as linked for as long as the portal runs.
func linkQueueMachine(ctx context.Context, db *store.Store, now time.Time) (int64, error) {
	hash := sha256.Sum256([]byte("devseed-" + string(queueMachine)))
	add := domain.MachineAdd{ID: queueMachine, EnrolledBy: "Mia", JoinHash: hash[:], JoinExpiresAt: now.Add(time.Hour), CreatedAt: now.Add(-48 * time.Hour)}
	if err := db.AddMachine(ctx, add); err != nil {
		return 0, wrap("add the queue machine", err)
	}
	join := domain.MachineJoin{ID: queueMachine, JoinHash: hash[:], Name: "build-queue", PubKey: bytes.Repeat([]byte{7}, 32), At: now.Add(-48 * time.Hour)}
	if err := db.JoinMachine(ctx, join); err != nil {
		return 0, wrap("join the queue machine", err)
	}
	gen, err := db.Linked(ctx, queueMachine, "devseed", "devseed", now.AddDate(100, 0, 0))
	if err != nil {
		return 0, wrap("link the queue machine", err)
	}
	return gen, wrap("note the queue machine's slots", db.NoteSlots(ctx, queueMachine, queueSlots))
}

// play starts the task at its time, and for the running one lets the queue machine take it and its parts come up.
func (q queueTask) play(ctx context.Context, db *store.Store, id domain.TaskID, now time.Time) error {
	clk := &handClock{now: now.Add(-q.ago)}
	svc := task.New(db, clk, task.Config{KeepWindow: 24 * time.Hour, TimeLimit: 4 * time.Hour, Answerable: map[domain.EventSource]bool{"github": true}})
	repo, err := domain.ParseRepo(q.repo)
	if err != nil {
		return fmt.Errorf("queue scene repository: %w", err)
	}
	s := &staged{player: &player{svc: svc, store: db, id: id, repo: repo, resultURL: resultBase() + string(id), runner: queueMachine, at: clk.Now}, clk: clk, db: db}
	if err := (scene{by: "Mia", spec: q.spec, source: "github", repo: q.repo, boxes: q.boxes}).start(ctx, s); err != nil {
		return err
	}
	if !q.running {
		return nil
	}
	for _, st := range setUp() {
		s.wait(time.Duration(st.wait) * 3 * time.Second)
		if err := st.do(ctx, s.player); err != nil {
			return err
		}
	}
	return nil
}
