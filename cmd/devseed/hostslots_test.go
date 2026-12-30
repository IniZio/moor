package main

import (
	"context"
	"testing"
)

func TestTheHostSceneSeedsAHostWhoseSetSlotsDifferFromItsRunners(t *testing.T) {
	db, _ := seededHosts(t)
	older, err := db.Machine(context.Background(), olderMachine)
	if err != nil {
		t.Fatal(err)
	}
	if older.SlotsSet == nil || *older.SlotsSet != 4 || older.Slots != 2 || older.SlotCount() != 4 {
		t.Errorf("older host reads set %v, reported %d, %d slots; want 4, 2, 4", older.SlotsSet, older.Slots, older.SlotCount())
	}
}
