package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const gib = int64(1) << 30

func testDiskLimits() diskLimits { return diskLimits{below: 5 * gib, step: 20 * gib, max: 60 * gib} }

func TestDiskDecide(t *testing.T) {
	for _, c := range []struct {
		name                            string
		requested, capacity, size, free int64 // in GiB
		want                            diskMove
		to                              int64
	}{
		{"room left", 20, 20, 18, 9, diskNothing, 0},
		{"exactly the floor free", 20, 20, 18, 5, diskNothing, 0},
		{"little free", 20, 20, 18, 4, diskGrow, 40},
		{"none free", 40, 40, 36, 0, diskGrow, 60},
		{"the last step stops at the cap", 45, 45, 41, 1, diskGrow, 60},
		{"claim not grown yet", 40, 20, 18, 1, diskWait, 0},
		{"guest not grown yet", 40, 40, 18, 1, diskWait, 0},
		{"guest not grown yet after the last step", 60, 60, 37, 1, diskWait, 0},
		{"at the cap", 60, 60, 54, 1, diskAtCap, 0},
		{"at the cap with room", 60, 60, 54, 20, diskNothing, 0},
		{"over the cap", 100, 100, 90, 1, diskAtCap, 0},
		{"claim with no size told", 0, 0, 18, 1, diskNothing, 0},
		{"claim with no capacity yet", 20, 0, 18, 1, diskNothing, 0},
	} {
		got, to := testDiskLimits().decide(c.requested*gib, c.capacity*gib, c.size*gib, c.free*gib)
		if got != c.want || to != c.to*gib {
			t.Errorf("%s: move %d to %d GiB, want %d to %d", c.name, got, to/gib, c.want, c.to)
		}
	}
}

// diskKubectl prints dir/objects.json for a get. An exec prints dir/disk, or hangs or fails for the pod dir/slow or
// dir/fails names, and a patch fails with the words of dir/refuse when it exists.
const diskKubectl = `#!/bin/sh
d=$(dirname "$0")
case "$3" in
get) cat "$d/objects.json" ;;
exec) [ "$(cat "$d/slow" 2>/dev/null)" != "$4" ] || exec sleep 30
  echo "exec $4 $6 $7" >> "$d/log"
  [ "$(cat "$d/fails" 2>/dev/null)" != "$4" ] || { echo 'moor-vmhost: no answer from the guest' >&2; exit 1; }
  cat "$d/disk" ;;
patch) echo "patch $5 $8" >> "$d/log"; if [ -e "$d/refuse" ]; then cat "$d/refuse" >&2; exit 1; fi ;;
*) echo "$3" >> "$d/log" ;;
esac
`

type diskFake struct {
	*podFake
	w     *diskWatch
	notes []string
}

func newDiskFake(t *testing.T) *diskFake {
	t.Helper()
	f := &diskFake{podFake: newPodFake(t, "")}
	f.put(t, "kubectl", diskKubectl)
	f.w = &diskWatch{p: f.p, limits: testDiskLimits(), disks: map[string]*podDisk{}}
	f.p.TellNotes(func(fence wire.Fence, phase, detail string) {
		f.notes = append(f.notes, fmt.Sprintf("%s.%d.%d %s", fence.Task, fence.Run, fence.Gen, domain.NoteText(phase, detail)))
	})
	return f
}

func (f *diskFake) put(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// tick is one tick with each look ended, over a pod and its claim, whose guest has size and free, all in GiB.
func (f *diskFake) tick(t *testing.T, requested, capacity, size, free int64) {
	t.Helper()
	f.put(t, "objects.json", podObjects(diskPod("t1", true), claimOf("t1", requested, capacity, "")))
	f.tickAs(t, size, free)
}

func (f *diskFake) tickAs(t *testing.T, size, free int64) {
	t.Helper()
	f.put(t, "disk", fmt.Sprintf(`{"size":%d,"free":%d,"volume":1}`, size*gib, free*gib))
	f.w.tick(context.Background())
	f.w.wg.Wait()
}

func diskPod(task string, ready bool) string {
	return strings.Replace(podItem("Pod", task, "2", "1", ready), `"moor.task"`, `"moor.disk":"told","moor.task"`, 1)
}

func claimOf(task string, requested, capacity int64, failed string) string {
	return fmt.Sprintf(`{"kind":"PersistentVolumeClaim","metadata":{"name":"moor-%s","labels":{"moor.task":"%s","moor.run":"2","moor.gen":"1","moor.pod":"up"}},
"spec":{"resources":{"requests":{"storage":"%dGi"}}},"status":{"phase":"Bound","capacity":{"storage":"%dGi"},"conditions":[{"type":"ControllerResizeError","status":"%s","message":"%s"}]}}`,
		task, task, requested, capacity, map[bool]string{true: "True", false: "False"}[failed != ""], failed)
}

func (f *diskFake) check(t *testing.T, patches int, notes ...string) {
	t.Helper()
	if got := strings.Count(f.log(t), "patch "); got != patches {
		t.Errorf("%d patches, want %d; calls\n%s", got, patches, f.log(t))
	}
	if got, want := strings.Join(f.notes, "\n"), strings.Join(notes, "\n"); got != want {
		t.Errorf("told\n%s\nwant\n%s", got, want)
	}
}

func TestDiskGrowsOnceAStepAndTellsIt(t *testing.T) {
	f := newDiskFake(t)
	f.tick(t, 20, 20, 18, 10)
	f.check(t, 0)
	f.tick(t, 20, 20, 18, 4)
	if want := `patch moor-t1 {"spec":{"resources":{"requests":{"storage":"40Gi"}}}}`; !strings.Contains(f.log(t), want) {
		t.Fatalf("calls\n%s\nwant %s", f.log(t), want)
	}
	f.tick(t, 40, 20, 18, 3)
	f.tick(t, 40, 40, 18, 2)
	f.check(t, 1)
	f.tick(t, 40, 40, 36, 20)
	f.tick(t, 40, 40, 36, 20)
	f.check(t, 1, "t1.2.1 disk: grew to 40 GiB")
	f.tick(t, 40, 40, 36, 1)
	f.tick(t, 60, 60, 54, 1)
	f.tick(t, 60, 60, 54, 1)
	f.check(t, 2, "t1.2.1 disk: grew to 40 GiB", "t1.2.1 disk: grew to 60 GiB", "t1.2.1 disk: reached its 60 GiB limit with under 5 GiB free")
}

func TestDiskTellsARefusalOnceAndDoesNotAskAgainAtOnce(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "refuse", `Error from server (Forbidden): persistentvolumeclaims "moor-t1" is forbidden: exceeded quota: disk`)
	f.tick(t, 20, 20, 18, 4)
	f.tick(t, 20, 20, 18, 4)
	f.check(t, 1, "t1.2.1 disk: could not grow to 40 GiB: exceeded quota: disk")
}

func TestDiskAsksAgainAfterTheClusterDidNotAnswer(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "refuse", "Unable to connect to the server: i/o timeout")
	f.tick(t, 20, 20, 18, 4)
	f.tick(t, 20, 20, 18, 4)
	f.check(t, 2)
}

func TestDiskTellsAResizeTheClusterFailed(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "objects.json", podObjects(diskPod("t1", true), claimOf("t1", 40, 20, "no room on any node")))
	f.tickAs(t, 18, 1)
	f.tickAs(t, 18, 1)
	f.check(t, 0, "t1.2.1 disk: could not grow to 40 GiB: no room on any node")
}

func TestDiskOfAPodThatIsNotUpIsLeftAlone(t *testing.T) {
	down := strings.Replace(claimOf("t1", 20, 20, ""), `"moor.pod":"up"`, `"moor.pod":"down"`, 1)
	for name, objects := range map[string]string{
		"asleep":      podObjects(claimOf("t1", 20, 20, "")),
		"not ready":   podObjects(diskPod("t1", false), claimOf("t1", 20, 20, "")),
		"going down":  podObjects(diskPod("t1", true), down),
		"without one": podObjects(diskPod("t1", true)),
	} {
		f := newDiskFake(t)
		f.put(t, "objects.json", objects)
		f.tickAs(t, 18, 1)
		if got := f.log(t); got != "" {
			t.Errorf("%s: calls\n%s", name, got)
		}
	}
}

func TestAPodNotMarkedAsTellingItsDiskIsNeverAsked(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "objects.json", podObjects(podItem("Pod", "t1", "2", "1", true), claimOf("t1", 20, 20, "")))
	f.tickAs(t, 18, 0)
	if got := f.log(t); got != "" {
		t.Fatalf("calls\n%s\nwant no exec, which would boot a second VM", got)
	}
}

func TestDiskOfAPodThatFailsToTellItNeverGrows(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "fails", "moor-t1")
	f.tick(t, 20, 20, 18, 0)
	f.tick(t, 20, 20, 18, 0)
	f.check(t, 0)
}

func TestASlowPodDelaysNoOther(t *testing.T) {
	f := newDiskFake(t)
	f.put(t, "slow", "moor-t1")
	f.put(t, "disk", fmt.Sprintf(`{"size":%d,"free":0}`, 18*gib))
	f.put(t, "objects.json", podObjects(diskPod("t1", true), claimOf("t1", 20, 20, ""), diskPod("t2", true), claimOf("t2", 20, 20, "")))
	ctx, cancel := context.WithCancel(context.Background())
	f.w.tick(ctx)
	for end := time.Now().Add(10 * time.Second); !strings.Contains(f.log(t), "patch moor-t2 "); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("t2 did not grow")
		}
	}
	f.w.mu.Lock()
	slow := f.w.disks["t1"].busy
	f.w.mu.Unlock()
	if !slow {
		t.Error("the slow pod's look ended first")
	}
	cancel()
	f.w.wg.Wait()
}

func TestDiskFlags(t *testing.T) {
	base := []string{"-portal", "wss://p/runner/link", "-id", "r1", "-key", "k", "-provider", "kube"}
	vm := append(append([]string{}, base...), "-pod-shape", "vm", "-vmhost-image", "v")
	for _, c := range []struct {
		args []string
		want diskLimits
	}{
		{nil, testDiskLimits()},
		{[]string{"-pod-storage", "60Gi"}, diskLimits{}},
		{[]string{"-pod-storage-max", "20Gi"}, diskLimits{}},
		{[]string{"-pod-storage", "10Gi", "-pod-storage-max", "30Gi", "-disk-step", "10Gi", "-disk-grow-below", "512Mi"}, diskLimits{below: gib / 2, step: 10 * gib, max: 30 * gib}},
	} {
		if o, err := parse(append(append([]string{}, vm...), c.args...)); err != nil || o.disk != c.want {
			t.Errorf("%v: %+v, %v, want %+v", c.args, o.disk, err, c.want)
		}
	}
	for want, args := range map[string][]string{
		"-pod-storage-max 10Gi is less than -pod-storage 20Gi": {"-pod-storage-max", "10Gi"},
		"-disk-step 2Gi: want at least a tenth":                {"-disk-step", "2Gi"},
		"-disk-step: \"lots\" is not a size":                   {"-disk-step", "lots"},
		"-disk-grow-below 0: want more than 0":                 {"-disk-grow-below", "0"},
		"-disk-grow-below 20Gi: want more than 0 and less":     {"-disk-grow-below", "20Gi"},
	} {
		if _, err := parse(append(append([]string{}, vm...), args...)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
	if o, err := parse(append(append([]string{}, base...), "-boxhost-image", "b", "-pod-storage-max", "1Gi")); err != nil || o.disk != (diskLimits{}) {
		t.Errorf("the boxhost shape: %+v, %v, want the disk flags ignored", o.disk, err)
	}
}
