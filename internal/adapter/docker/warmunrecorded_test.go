package docker

import (
	"context"
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestAWarmStateWithNoRowGoesOnceADayOldUnlessAContainerUsesItOrABuildRuns(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rowImg, rowVol := plantWarm(t, d, cfg.Prefix, "row", true, true)
	orphanImg, orphanVol := plantWarm(t, d, cfg.Prefix, "orphan", true, true)
	usedImg, usedVol := plantWarm(t, d, cfg.Prefix, "used", true, true)
	otherImg, otherVol := plantWarm(t, d, cfg.Prefix+"-other", "elsewhere", true, true)
	user := cfg.Prefix + "-t1-box"
	sh(t, "docker", "create", "--name", user, usedImg)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", user).CombinedOutput() })
	known := []string{"row"}
	// The objects were made just now, so a cutoff an hour ago makes them 23 hours old, and one an hour ahead 25.
	young, old := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)

	keepsWhileYoungOrBuilding(t, d, known, young, old)
	assertPresent(t, true, object{"image", orphanImg}, object{"volume", orphanVol})

	got, err := d.RemoveUnrecorded(ctx, known, old)
	if err != nil || len(got) != 1 || got[0].Key != "orphan" || got[0].Image != orphanImg || got[0].Volume != orphanVol {
		t.Fatalf("25 hours old, removed %+v, %v, want only the state of orphan", got, err)
	}
	assertPresent(t, false, object{"image", orphanImg}, object{"volume", orphanVol})
	assertPresent(t, true, object{"image", rowImg}, object{"volume", rowVol}, object{"image", usedImg}, object{"volume", usedVol},
		object{"image", otherImg}, object{"volume", otherVol})
	if again, err := d.RemoveUnrecorded(ctx, known, old); err != nil || len(again) != 0 {
		t.Errorf("a repeat removed %+v, %v, want nothing", again, err)
	}

	sh(t, "docker", "rm", user)
	got, err = d.RemoveUnrecorded(ctx, known, old)
	if err != nil || !slices.Equal(goneKeys(WarmRemoval{Gone: got}), []string{"used"}) {
		t.Errorf("once no container used it, removed %+v, %v, want used", got, err)
	}
	assertPresent(t, true, object{"image", rowImg}, object{"volume", rowVol})
}

// keepsWhileYoungOrBuilding checks that nothing goes at 23 hours old, nor at 25 while a build runs.
func keepsWhileYoungOrBuilding(t *testing.T, d *Docker, known []string, young, old time.Time) {
	t.Helper()
	ctx := context.Background()
	if got, err := d.RemoveUnrecorded(ctx, known, young); err != nil || len(got) != 0 {
		t.Fatalf("23 hours old, removed %+v, %v, want nothing", got, err)
	}
	d.warming.Lock()
	got, err := d.RemoveUnrecorded(ctx, known, old)
	d.warming.Unlock()
	if err != nil || len(got) != 0 {
		t.Fatalf("while a build runs, removed %+v, %v, want nothing", got, err)
	}
}
