package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// addDevice keeps an undecided sign-in started at at, which ana's laptop says it is.
func addDevice(t *testing.T, s *Store, at time.Time) domain.DeviceSignIn {
	t.Helper()
	d := domain.DeviceSignIn{UserCode: "BCDFGHJK", DeviceHash: []byte("device-hash-1"), Name: "moor on laptop", Started: at, Expires: at.Add(10 * time.Minute)}
	if err := s.AddDeviceSignIn(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestADeviceSignInIsDecidedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	addDevice(t, s, at)
	got, err := s.DeviceSignIn(ctx, "BCDFGHJK", at.Add(time.Minute))
	if err != nil || got.Name != "moor on laptop" || !got.Started.Equal(at) {
		t.Fatalf("the pending sign-in reads %+v, %v", got, err)
	}
	if err := s.DecideDeviceSignIn(ctx, "BCDFGHJK", at.Add(2*time.Minute), domain.DeviceApproved, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideDeviceSignIn(ctx, "BCDFGHJK", at.Add(2*time.Minute), domain.DeviceApproved, "eve@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a second decision: %v", err)
	}
	if _, err := s.DeviceSignIn(ctx, "BCDFGHJK", at.Add(2*time.Minute)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a decided sign-in still reads as pending: %v", err)
	}
}

func TestADeviceSignInIsTakenOnceByItsDeviceCode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	d := addDevice(t, s, at)
	if got, err := s.TakeDeviceSignIn(ctx, d.DeviceHash, at.Add(time.Minute)); err != nil || got.Decision != domain.DevicePending {
		t.Fatalf("an undecided sign-in is taken as %+v, %v", got, err)
	}
	if err := s.DecideDeviceSignIn(ctx, "BCDFGHJK", at.Add(2*time.Minute), domain.DeviceApproved, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TakeDeviceSignIn(ctx, []byte("another-hash"), at.Add(2*time.Minute)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another device code took it: %v", err)
	}
	got, err := s.TakeDeviceSignIn(ctx, d.DeviceHash, at.Add(3*time.Minute))
	if err != nil || got.Decision != domain.DeviceApproved || got.Person != "ana@example.com" {
		t.Fatalf("taken as %+v, %v", got, err)
	}
	if _, err := s.TakeDeviceSignIn(ctx, d.DeviceHash, at.Add(3*time.Minute)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("taken twice: %v", err)
	}
}

func TestADeviceSignInPastItsTimeIsGoneAndTheNextStartDropsIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	old := domain.DeviceSignIn{UserCode: "BCDFGHJK", DeviceHash: []byte("old"), Started: at, Expires: at.Add(10 * time.Minute)}
	if err := s.AddDeviceSignIn(ctx, old); err != nil {
		t.Fatal(err)
	}
	late := at.Add(10 * time.Minute)
	if _, err := s.DeviceSignIn(ctx, old.UserCode, late); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("read past its time: %v", err)
	}
	if err := s.DecideDeviceSignIn(ctx, old.UserCode, late, domain.DeviceApproved, "ana@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("approved past its time: %v", err)
	}
	if _, err := s.TakeDeviceSignIn(ctx, old.DeviceHash, late); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("taken past its time: %v", err)
	}
	next := domain.DeviceSignIn{UserCode: "BCDFGHJK", DeviceHash: []byte("next"), Started: late, Expires: late.Add(10 * time.Minute)}
	if err := s.AddDeviceSignIn(ctx, next); err != nil {
		t.Fatalf("a start with the code of one past its time: %v", err)
	}
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM device_signins").Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d rows, %v, want only the new one", n, err)
	}
}
