package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnrolOnlyApprovalLeavesTheHostARunnerStartedWithoutIDFinds(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	s := newStandIns()
	p := &approvingPortal{}
	url := p.serve(t)
	if err := join(context.Background(), []string{"-enrol-only", "-portal", url, "-name", "cluster"}, s.env()); err != nil {
		t.Fatalf("join: %v\n%s", err, s.out.String())
	}
	if len(p.joins) != 1 || len(s.svc.units) != 0 {
		t.Fatalf("joins %+v units %+v, want one join and nothing started", p.joins, s.svc.units)
	}
	o, err := parse([]string{"-portal", "ws://p/runner/link"})
	if err != nil {
		t.Fatal(err)
	}
	if key := filepath.Join(data, "moor-runner", "m-7", "runner.key"); o.id != "m-7" || o.keyFile != key {
		t.Errorf("parsed id %q key %q, want m-7 and %s", o.id, o.keyFile, key)
	}
}

func TestRunnerWithoutIDRefusesUnlessExactlyOneHostJoined(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	portalOnly := []string{"-portal", "ws://p/runner/link"}
	if _, err := parse(portalOnly); err == nil || !strings.Contains(err.Error(), "-id") {
		t.Errorf("no host joined: err = %v, want one naming -id", err)
	}
	joinedAs(t, data, "m-1")
	if o, err := parse(portalOnly); err != nil || o.id != "m-1" {
		t.Errorf("one host joined: %+v %v", o, err)
	}
	joinedAs(t, data, "m-2")
	if _, err := parse(portalOnly); err == nil || !strings.Contains(err.Error(), "2 joined hosts") {
		t.Errorf("two hosts joined: err = %v, want a refusal", err)
	}
	if o, err := parse(append(portalOnly, "-id", "m-9", "-key", "/k")); err != nil || o.id != "m-9" || o.keyFile != "/k" {
		t.Errorf("given -id and -key: %+v %v", o, err)
	}
}

// joinedAs leaves the key of host id in the data folder, as a join by approval does.
func joinedAs(t *testing.T, data, id string) {
	t.Helper()
	dir := filepath.Join(data, "moor-runner", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runner.key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
}
