package docker

import (
	"context"
	"os/exec"
	"slices"
	"testing"
)

// plantWarm makes the two objects of a warm state by hand, as a build leaves them: an image committed from a Box
// with the product and key labels, and a golden volume with the same labels holding 1 MiB. product is the label's
// value, so a state of another adapter can be planted too.
func plantWarm(t *testing.T, d *Docker, product, key string, image, volume bool) (img, vol string) {
	t.Helper()
	img, vol = d.warmNames(key)
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "rmi", "-f", img).CombinedOutput()
		_, _ = exec.Command("docker", "volume", "rm", "-f", vol).CombinedOutput()
	})
	if volume {
		sh(t, "docker", "volume", "create", "--label", labelProduct+"="+product, "--label", labelWarm+"="+key, vol)
		sh(t, "docker", "run", "--rm", "--network", "none", "--user", "root", "-v", vol+":/v", "--entrypoint", "sh", testImages.Box,
			"-c", "head -c 1048576 /dev/zero > /v/blob")
	}
	if image {
		src := d.cfg.Prefix + "-plant"
		sh(t, "docker", "create", "--name", src, testImages.Box)
		sh(t, "docker", "commit", "--change", "LABEL "+labelProduct+"="+product, "--change", "LABEL "+labelWarm+"="+key, src, img)
		sh(t, "docker", "rm", src)
	}
	return img, vol
}

func exists(kind, name string) bool {
	return exec.Command("docker", kind, "inspect", name).Run() == nil
}

type object struct{ kind, name string }

// assertPresent fails for each object that is on the host when want is false, or missing when want is true.
func assertPresent(t *testing.T, want bool, objs ...object) {
	t.Helper()
	for _, o := range objs {
		if exists(o.kind, o.name) != want {
			t.Errorf("%s %s is present: %v, want %v", o.kind, o.name, !want, want)
		}
	}
}

func goneKeys(r WarmRemoval) []string {
	var keys []string
	for _, g := range r.Gone {
		keys = append(keys, g.Key)
	}
	return keys
}

func TestAWarmStateNoBoxRunsFromGoesWithItsGoldenVolumeAndABoxThatStillRunsFromOneKeepsIt(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	oldImg, oldVol := plantWarm(t, d, cfg.Prefix, "old", true, true)
	newImg, newVol := plantWarm(t, d, cfg.Prefix, "new", true, true)
	otherImg, otherVol := plantWarm(t, d, cfg.Prefix+"-other", "elsewhere", true, true)
	kept := cfg.Prefix + "-t1-box"
	sh(t, "docker", "create", "--name", kept, oldImg)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", kept).CombinedOutput() })

	got, err := d.RemoveWarm(context.Background(), []string{"old", "new", "elsewhere", "never-built"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Busy, []string{"old"}) || !slices.Equal(goneKeys(got), []string{"new"}) || got.Gone[0].Image != newImg || got.Gone[0].Volume != newVol {
		t.Fatalf("removed %+v, want only the state of key new, with old busy", got)
	}
	if g := got.Gone[0]; g.ImageBytes <= 0 || g.VolumeBytes < 1<<20 {
		t.Errorf("sizes %d and %d bytes, want the image's size and at least the volume's 1 MiB", g.ImageBytes, g.VolumeBytes)
	}
	assertPresent(t, false, object{"image", newImg}, object{"volume", newVol})
	assertPresent(t, true, object{"image", oldImg}, object{"volume", oldVol}, object{"image", otherImg}, object{"volume", otherVol})

	sh(t, "docker", "rm", kept)
	got, err = d.RemoveWarm(context.Background(), []string{"old"})
	if err != nil || !slices.Equal(goneKeys(got), []string{"old"}) || len(got.Busy) != 0 {
		t.Fatalf("after the Box went: %+v, %v", got, err)
	}
	assertPresent(t, false, object{"image", oldImg}, object{"volume", oldVol})
	if again, err := d.RemoveWarm(context.Background(), []string{"old"}); err != nil || len(again.Gone) != 0 || len(again.Busy) != 0 {
		t.Errorf("a repeat removed %+v, %v, want nothing and no error", again, err)
	}
	assertPresent(t, true, object{"image", otherImg}, object{"volume", otherVol})
}

func TestAWarmStateAStoppedBoxMountsTheGoldenVolumeOfIsKept(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	img, vol := plantWarm(t, d, cfg.Prefix, "mounted", true, true)
	holder := cfg.Prefix + "-holder"
	sh(t, "docker", "create", "--name", holder, "-v", vol+":/g:ro", testImages.Box)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", holder).CombinedOutput() })
	got, err := d.RemoveWarm(context.Background(), []string{"mounted"})
	if err != nil || !slices.Equal(got.Busy, []string{"mounted"}) || len(got.Gone) != 0 {
		t.Fatalf("removed %+v, %v, want the key busy", got, err)
	}
	assertPresent(t, true, object{"image", img}, object{"volume", vol})
}

// plantBuilder makes what a build that died leaves of its Box: a container with a network and a volume of the builder's prefix.
func plantBuilder(t *testing.T, builder string) []object {
	t.Helper()
	sh(t, "docker", "network", "create", "--label", labelProduct+"="+builder, builder+"-net")
	sh(t, "docker", "volume", "create", "--label", labelProduct+"="+builder, builder+"-vol")
	sh(t, "docker", "create", "--name", builder+"-box", "--label", labelProduct+"="+builder, "--network", builder+"-net", "-v", builder+"-vol:/v", testImages.Box)
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "rm", "-f", builder+"-box").CombinedOutput()
		_, _ = exec.Command("docker", "network", "rm", builder+"-net").CombinedOutput()
		_, _ = exec.Command("docker", "volume", "rm", "-f", builder+"-vol").CombinedOutput()
	})
	return []object{{"container", builder + "-box"}, {"network", builder + "-net"}, {"volume", builder + "-vol"}}
}

func TestWhatABuildThatDiedLeftGoesAtTheNextCallAndAReadyStateStays(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	readyImg, readyVol := plantWarm(t, d, cfg.Prefix, "ready", true, true)
	_, halfVol := plantWarm(t, d, cfg.Prefix, "half", false, true)
	lonelyImg, _ := plantWarm(t, d, cfg.Prefix, "lonely", true, false)
	_, otherVol := plantWarm(t, d, cfg.Prefix+"-other", "elsewhere", false, true)
	dead := append(plantBuilder(t, cfg.Prefix+"-wb"), object{"volume", halfVol}, object{"image", lonelyImg})

	d.warming.Lock()
	got, err := d.RemoveWarm(context.Background(), nil)
	d.warming.Unlock()
	if err != nil || len(got.Leftovers) != 0 {
		t.Fatalf("while a build runs, removed %+v, %v, want nothing touched", got, err)
	}
	assertPresent(t, true, dead...)

	got, err = d.RemoveWarm(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertPresent(t, false, dead...)
	for _, o := range dead {
		if !slices.Contains(got.Leftovers, o.kind+" "+o.name) {
			t.Errorf("%s %s is not reported among %q", o.kind, o.name, got.Leftovers)
		}
	}
	assertPresent(t, true, object{"image", readyImg}, object{"volume", readyVol}, object{"volume", otherVol})
	if again, err := d.RemoveWarm(context.Background(), nil); err != nil || len(again.Leftovers) != 0 {
		t.Errorf("a repeat removed %+v, %v, want nothing", again, err)
	}
}
