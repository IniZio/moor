package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// claimRig is the portal's asks over a pool of a few connections on a fresh database. An Apply of a saved task's
// proposal waits slow after its save, as a slow GitHub read does, and holds no connection while it waits.
type claimRig struct {
	t       *testing.T
	db      *store.Store
	a       asks
	entered chan struct{}
	n       int
	dsn     string
}

func newClaimRig(t *testing.T, conns int32, slow time.Duration) *claimRig {
	t.Helper()
	dsn := pgtest.SchemaDSN(t)
	db, err := store.OpenIn(context.Background(), dsn, "", conns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	r := &claimRig{t: t, db: db, entered: make(chan struct{}, 16), dsn: dsn}
	r.a = asks{db: db, taskSpecs: taskspec.New(db, taskSpecParser{}, systemClock{}), specSaved: func(ctx context.Context, _ string, _ domain.SettingsVersion, _ domain.Person, _ domain.Sight) {
		r.entered <- struct{}{}
		select {
		case <-ctx.Done():
		case <-time.After(slow):
		}
	}}
	return r
}

const claimSpec = "name: Check\non:\n  workflow_dispatch:\nprompt: Read the map.\n"

// proposal is a new saved task at v1 and its agent's open proposal of v2.
func (r *claimRig) proposal() domain.Ask {
	r.t.Helper()
	r.n++
	ctx, file := context.Background(), fmt.Sprintf("tasks/check-%d.yaml", r.n)
	if _, err := r.a.taskSpecs.Save(ctx, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Text: claimSpec, By: "Mia"}}); err != nil {
		r.t.Fatal(err)
	}
	ask, err := r.db.AddAsk(ctx, domain.Ask{
		Key: "k-" + file, Kind: domain.AskPropose, From: domain.ServicePerson("nightly"), Text: "Reword it",
		Spec: &domain.SpecChange{File: file, Base: 1, Text: strings.Replace(claimSpec, "the map", "the whole map", 1)},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return ask
}

// decide answers ask as Mia within 20 seconds, as a press or a click does.
func (r *claimRig) decide(ask domain.Ask, answer string) (domain.Ask, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return r.a.Answer(ctx, "", ask.ID, answer, "Mia", domain.Sight{})
}

// inWork waits for n decisions to reach their slow work.
func (r *claimRig) inWork(n int) {
	r.t.Helper()
	for range n {
		select {
		case <-r.entered:
		case <-time.After(20 * time.Second):
			r.t.Fatalf("waited 20s for %d decisions to reach their work", n)
		}
	}
}

// readsAtOnce fails the test when an ordinary read of the asks waits 2 seconds or more for a connection.
func (r *claimRig) readsAtOnce() {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := r.db.Asks(ctx, ""); err != nil || time.Since(start) >= 2*time.Second {
		r.t.Errorf("the asks read took %v (%v), want under 2s beside the decisions", time.Since(start), err)
	}
}

func TestFiveAppliesOfFiveAsksOnAPoolOfFiveEndAndAReadBesideThemAnswersAtOnce(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 3*time.Second)
	var wg sync.WaitGroup
	got, errs := make([]domain.Ask, 5), make([]error, 5)
	for i := range 5 {
		ask := r.proposal()
		wg.Go(func() { got[i], errs[i] = r.decide(ask, domain.ApplyAnswer) })
	}
	r.inWork(5)
	r.readsAtOnce()
	wg.Wait()
	for i := range 5 {
		if errs[i] != nil || got[i].Answer != domain.ApplyAnswer {
			t.Errorf("Apply %d: %+v, %v; want it applied", i, got[i], errs[i])
		}
	}
}

func TestSixPressesOnOneAskDecideItOnceAndTellTheOtherFiveAtOnce(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 3*time.Second)
	ask := r.proposal()
	var wg sync.WaitGroup
	start := make(chan struct{})
	got, errs, took := make([]domain.Ask, 6), make([]error, 6), make([]time.Duration, 6)
	for i := range 6 {
		wg.Go(func() {
			<-start
			at := time.Now()
			got[i], errs[i] = r.decide(ask, domain.ApplyAnswer)
			took[i] = time.Since(at)
		})
	}
	close(start)
	r.inWork(1)
	r.readsAtOnce()
	wg.Wait()
	won := 0
	for i := range 6 {
		switch {
		case errs[i] == nil && got[i].Answer == domain.ApplyAnswer:
			won++
		case !errors.Is(errs[i], errDecidingNow) && !strings.HasSuffix(fmt.Sprint(errs[i]), "refused: answered already") || took[i] >= 2*time.Second:
			t.Errorf("press %d: %v after %v, want the sentence at once", i, errs[i], took[i])
		}
	}
	if won != 1 {
		t.Errorf("%d presses decided the ask, want 1", won)
	}
}
