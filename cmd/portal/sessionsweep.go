package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/settings"
)

// sessionSweepSoon is how long a pass that stopped at its bound waits for the next one, and how long a starting portal
// waits for its first, so a deploy that starts several replicas does not have each list the bucket as it starts.
const sessionSweepSoon = time.Minute

// sessionSweepOf is the sweep of saved sessions: where they are saved, nothing on a portal with no blob store, which
// saves none. The days are the settings', read at each pass.
func sessionSweepOf(cfg config, db *store.Store, svc *settings.Service, log *slog.Logger) *machine.SessionSweep {
	if !keepsFiles(cfg.blobStore) {
		return nil
	}
	return &machine.SessionSweep{
		Blobs: cfg.blobStore, Rows: db, Clock: systemClock{}, Log: log,
		Days: func(ctx context.Context) (int, error) {
			s, err := svc.Newest(ctx)
			if err != nil {
				return 0, fmt.Errorf("read the settings: %w", err)
			}
			return s.SessionDays, nil
		},
	}
}

// sweepSessions sweeps a minute after it starts and then every interval, hourly when zero, until ctx ends. Every replica does, as
// every replica sweeps sign-ins and owed deliveries: a pass is safe beside another's. A pass that stopped at its
// bound is followed soon by the next, which goes on from there.
func sweepSessions(ctx context.Context, s *machine.SessionSweep, every time.Duration) {
	if every <= 0 {
		every = time.Hour
	}
	for wait := min(every, sessionSweepSoon); (wallClock{}).Wait(ctx, wait); {
		wait = every
		if s.Pass(ctx).More {
			wait = min(every, sessionSweepSoon)
		}
	}
}
