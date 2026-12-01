package domain

import "testing"

func TestALockTakesWhatAStartRanOnOnceAndNeverChangesWhatItHas(t *testing.T) {
	l := Lock{Repo: "github.com/example-org/shop-web", Unknown: map[string]string{"commit": "x", "box_image": "x", "harness": "x", "model": "x"}}
	first := Started{Commit: "5f0e2b19c4d7a1b2c3d4e5f60718293a4b5c6d7e", BoxImage: "sha256:b1", Harness: "claude 2.1.326"}
	if !l.Fill(first) || l.Commit != first.Commit || l.BoxImage != "sha256:b1" || l.Harness != "claude 2.1.326" {
		t.Fatalf("the lock after the first start is %+v", l)
	}
	if len(l.Unknown) != 1 || l.Unknown["model"] == "" {
		t.Fatalf("the lock still lacks %v, want only the model", l.Unknown)
	}
	if l.Fill(Started{Commit: "0123456789abcdef0123456789abcdef01234567", BoxImage: "sha256:b2", Harness: "claude 2.2.0"}) || l.BoxImage != "sha256:b1" {
		t.Fatalf("a later start on other inputs changed the lock to %+v", l)
	}
}
