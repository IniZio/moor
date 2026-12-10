package docker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAWaitForAnotherRepositorysWarmWorkEndsWithItsContext(t *testing.T) {
	t.Parallel()
	for name, call := range map[string]func(context.Context, *Docker) error{
		"save": func(ctx context.Context, d *Docker) error {
			_, err := d.SaveWarm(ctx, WarmSave{Key: "k1", Box: Key{Task: "p1", Run: 1, Gen: 1}})
			return err
		},
		"check": func(ctx context.Context, d *Docker) error {
			_, err := d.CheckWarm(ctx, WarmBuild{Key: "k1", Task: "p1"})
			return err
		},
		"build": func(ctx context.Context, d *Docker) error {
			_, err := d.BuildWarm(ctx, WarmBuild{Key: "k1", Task: "p1"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, err := New(Config{Prefix: "moorft-wait"})
			if err != nil {
				t.Fatal(err)
			}
			d.warming.Lock()
			defer d.warming.Unlock()
			waitsUntilCancelled(t, func(ctx context.Context) error { return call(ctx, d) })
		})
	}
}

func waitsUntilCancelled(t *testing.T, call func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- call(ctx) }()
	select {
	case err := <-ended:
		t.Fatalf("it did not wait for the work under way: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled wait gave %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("still waiting 5s after its context ended")
	}
}
