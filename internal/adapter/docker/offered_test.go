package docker

import (
	"context"
	"testing"
)

func TestTheGitMirrorsAreReadWithTheBoxImageTheHostFlagOrThePortalNames(t *testing.T) {
	fakeDocker(t)
	d, err := New(Config{Prefix: "moorft-offered"})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.boxImage(); got != "" {
		t.Fatalf("with no flag and nothing offered the image is %q, want none", got)
	}
	if listed, err := d.ListGitCache(context.Background()); err != nil || len(listed) != 0 {
		t.Fatalf("listed %+v, %v with no image, want no mirrors and no error", listed, err)
	}
	if err := d.Pull(context.Background(), Images{Box: "example.test/box:offered"}); err != nil {
		t.Fatal(err)
	}
	if got := d.boxImage(); got != "example.test/box:offered" {
		t.Errorf("after the portal offered a Box image it is %q, want the offered one", got)
	}
	if err := d.Pull(context.Background(), Images{Desk: "example.test/desk:offered"}); err != nil {
		t.Fatal(err)
	}
	if got := d.boxImage(); got != "example.test/box:offered" {
		t.Errorf("an offer with no Box image left the Box image %q, want the earlier offer", got)
	}
	flagged, err := New(Config{Prefix: "moorft-offered2", Images: Images{Box: "example.test/box:flag"}})
	if err != nil {
		t.Fatal(err)
	}
	flagged.noteOffered(Images{Box: "example.test/box:offered"})
	if got := flagged.boxImage(); got != "example.test/box:flag" {
		t.Errorf("with a flag and an offer the image is %q, want the flag", got)
	}
}
