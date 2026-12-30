package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// olderMachine is the host of a runner that links and reports nothing of what its host can do, as a runner built before the report does.
const olderMachine domain.RunnerID = "older-1"

// seedHosts gives the Hosts page what each host can do: the queue host reports every need but /dev/kvm, and a second
// host, offline for three days, has a runner that reports none and two slots, which Mia set to four. It is not part of seedQueue because that scene holds one host.
func seedHosts(ctx context.Context, db *store.Store, now time.Time) error {
	queue, err := db.Machine(ctx, queueMachine)
	if err != nil {
		return wrap("read the queue host", err)
	}
	swap := uint64(6 << 30)
	facts := domain.HostFacts{
		Tun: true, TunOpen: true, SwapFree: &swap, SwapFloor: 2 << 30, Processors: 8, CPUFloor: 2, UserManager: true, Linger: true,
	}
	if _, err := db.NoteCan(ctx, queueMachine, queue.LinkGen, &facts); err != nil {
		return wrap("note what the queue host can do", err)
	}
	if _, err := db.Machine(ctx, olderMachine); !errors.Is(err, domain.ErrNotFound) {
		return wrap("seeded older host", err)
	}
	hash := sha256.Sum256([]byte("devseed-" + string(olderMachine)))
	add := domain.MachineAdd{ID: olderMachine, EnrolledBy: "Mia", JoinHash: hash[:], JoinExpiresAt: now.Add(time.Hour), CreatedAt: now.Add(-96 * time.Hour)}
	if err := db.AddMachine(ctx, add); err != nil {
		return wrap("add the older host", err)
	}
	join := domain.MachineJoin{ID: olderMachine, JoinHash: hash[:], Name: "build-older", PubKey: bytes.Repeat([]byte{9}, 32), At: now.Add(-96 * time.Hour)}
	if err := db.JoinMachine(ctx, join); err != nil {
		return wrap("join the older host", err)
	}
	if _, err = db.Linked(ctx, olderMachine, "devseed", "devseed", now.Add(-72*time.Hour)); err != nil {
		return wrap("link the older host", err)
	}
	if err := db.NoteSlots(ctx, olderMachine, 2); err != nil {
		return wrap("note the older host's slots", err)
	}
	four := 4
	return wrap("set the older host's slots", db.SetMachineSlots(ctx, olderMachine, &four))
}
