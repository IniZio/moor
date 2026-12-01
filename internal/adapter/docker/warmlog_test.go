package docker

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestAWarmBuildGivesTheTailOfItsSetupOutputAndTheImageSizeAndAFailureGivesItsTail(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	url, host, head, _ := gitSource(t)
	portal, _ := fakePortal(t, host)
	dropWarm(t, d, "l1")
	dropWarm(t, d, "l2")
	b := WarmBuild{Key: "l1", Task: "wl1", Checkout: Checkout{URL: url, Host: host, Commit: head}, Portal: portal, BoxToken: "box.t", Setup: "seq 1 250"}
	built, err := d.BuildWarmOutput(context.Background(), b)
	ws, output := built.State, built.Output
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	lines := strings.Split(output, "\n")
	if len(lines) != 200 || lines[0] != "51" || lines[199] != "250" {
		t.Errorf("the output has %d lines from %q to %q, want the last 200", len(lines), lines[0], lines[len(lines)-1])
	}
	if want := d.imageBytes(context.Background(), ws.Image); ws.ImageBytes <= 0 || ws.ImageBytes != want {
		t.Errorf("the state's image is %d bytes, Docker lists %d", ws.ImageBytes, want)
	}
	b.Key, b.Task, b.Setup = "l2", "wl2", "seq 1 300; echo the setup broke >&2; exit 7"
	_, err = d.BuildWarmOutput(context.Background(), b)
	var oe *OutputError
	if !errors.As(err, &oe) || !strings.Contains(oe.Reason, "the setup broke") {
		t.Fatalf("a failing build gave %v, want an OutputError with its reason", err)
	}
	tail := strings.Split(oe.Tail, "\n")
	if len(tail) != 200 || tail[199] != "the setup broke" || tail[198] != strconv.Itoa(300) {
		t.Errorf("the failure's tail has %d lines ending %q, want the last 200", len(tail), tail[len(tail)-1])
	}
}
