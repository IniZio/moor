package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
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
	if !slices.Equal(got.Busy, []string{"old"}) || len(got.Gone) != 1 || got.Gone[0].Key != "new" || got.Gone[0].Image != newImg || got.Gone[0].Volume != newVol {
		t.Fatalf("removed %+v, want only the state of key new, with old busy", got)
	}
	if g := got.Gone[0]; g.ImageBytes <= 0 || g.VolumeBytes < 1<<20 {
		t.Errorf("sizes %d and %d bytes, want the image's size and at least the volume's 1 MiB", g.ImageBytes, g.VolumeBytes)
	}
	if exists("image", newImg) || exists("volume", newVol) {
		t.Error("the state nobody runs from is still on the host")
	}
	for _, kept := range [][2]string{{"image", oldImg}, {"volume", oldVol}, {"image", otherImg}, {"volume", otherVol}} {
		if !exists(kept[0], kept[1]) {
			t.Errorf("%s %s is gone, want it kept", kept[0], kept[1])
		}
	}

	sh(t, "docker", "rm", kept)
	got, err = d.RemoveWarm(context.Background(), []string{"old"})
	if err != nil || len(got.Gone) != 1 || got.Gone[0].Key != "old" || len(got.Busy) != 0 {
		t.Fatalf("after the Box went: %+v, %v", got, err)
	}
	if exists("image", oldImg) || exists("volume", oldVol) {
		t.Error("the state is still on the host once no Box runs from it")
	}
	if again, err := d.RemoveWarm(context.Background(), []string{"old"}); err != nil || len(again.Gone) != 0 || len(again.Busy) != 0 {
		t.Errorf("a repeat removed %+v, %v, want nothing and no error", again, err)
	}
	if !exists("image", otherImg) || !exists("volume", otherVol) {
		t.Error("the state of another adapter's prefix went")
	}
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
	if !exists("image", img) || !exists("volume", vol) {
		t.Error("a state a Box mounts was removed")
	}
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
	builder := cfg.Prefix + "-wb"
	sh(t, "docker", "network", "create", "--label", labelProduct+"="+builder, builder+"-net")
	sh(t, "docker", "volume", "create", "--label", labelProduct+"="+builder, builder+"-vol")
	sh(t, "docker", "create", "--name", builder+"-box", "--label", labelProduct+"="+builder, "--network", builder+"-net", "-v", builder+"-vol:/v", testImages.Box)
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "rm", "-f", builder+"-box").CombinedOutput()
		_, _ = exec.Command("docker", "network", "rm", builder+"-net").CombinedOutput()
		_, _ = exec.Command("docker", "volume", "rm", "-f", builder+"-vol").CombinedOutput()
	})
	left := func() bool {
		return exists("volume", halfVol) || exists("image", lonelyImg) || exists("container", builder+"-box") || exists("network", builder+"-net") || exists("volume", builder+"-vol")
	}

	d.warming.Lock()
	got, err := d.RemoveWarm(context.Background(), nil)
	d.warming.Unlock()
	if err != nil || len(got.Leftovers) != 0 || !left() {
		t.Fatalf("while a build runs, removed %+v, %v (left over: %v), want nothing touched", got, err, left())
	}

	got, err = d.RemoveWarm(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if left() {
		t.Errorf("a build's leftovers are still on the host: %+v", got)
	}
	for _, name := range []string{halfVol, lonelyImg, builder + "-box", builder + "-net", builder + "-vol"} {
		if !slices.ContainsFunc(got.Leftovers, func(l string) bool { return strings.HasSuffix(l, " "+name) }) {
			t.Errorf("%s is not reported among %q", name, got.Leftovers)
		}
	}
	if !exists("image", readyImg) || !exists("volume", readyVol) {
		t.Error("a ready state was taken for a leftover")
	}
	if !exists("volume", otherVol) {
		t.Error("the half state of another adapter's prefix went")
	}
	if again, err := d.RemoveWarm(context.Background(), nil); err != nil || len(again.Leftovers) != 0 {
		t.Errorf("a repeat removed %+v, %v, want nothing", again, err)
	}
}
