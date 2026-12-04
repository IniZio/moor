package dockertest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const helperEnv = "DOCKERTEST_HELPER_NAME"

// alpine is the small image the e2e rigs run, pinned.
const alpine = "alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f"

func docker(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
}

// wantExist fails the test for each object of objs, a kind for a name, whose existence is not want.
func wantExist(t *testing.T, objs map[string]string, want bool, why string) {
	t.Helper()
	for name, kind := range objs {
		if got := exec.Command("docker", kind, "inspect", name).Run() == nil; got != want {
			t.Errorf("%s %s exists is %v, want %v: %s", kind, name, got, want, why)
		}
	}
}

// startOwner starts the run that makes the objects of name and returns once it has made them.
func startOwner(t *testing.T, name string) *exec.Cmd {
	t.Helper()
	run := exec.Command(os.Args[0], "-test.run=^TestOwnerMakesObjects$")
	run.Env = append(os.Environ(), helperEnv+"="+name)
	run.Stderr = os.Stderr
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = run.Process.Kill(); _ = run.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "made" {
		t.Fatalf("the owning run said %q, want made", line)
	}
	return run
}

func sweep(t *testing.T) {
	t.Helper()
	if err := Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestOwnerMakesObjects is the run that gets killed: started by the test below with a name, it makes a network, a
// volume and a container using both, all its own, says so and waits to be killed. Run as itself it does nothing.
func TestOwnerMakesObjects(t *testing.T) {
	name := os.Getenv(helperEnv)
	if name == "" {
		return
	}
	docker(t, Owned([]string{"network", "create", name + "-net"})...)
	docker(t, Owned([]string{"volume", "create", name + "-vol"})...)
	docker(t, Owned([]string{"run", "-d", "--name", name + "-ctr", "--network", name + "-net", "-v", name + "-vol:/v", alpine, "sleep", "600"})...)
	fmt.Println("made")
	select {}
}

func TestSweepsAtOnceEachRemoveTheEndedRunsObjectsWithoutError(t *testing.T) {
	if os.Getenv("MOOR_TEST_DOCKER") != "1" {
		t.Skip("MOOR_TEST_DOCKER is not 1: this test makes real Docker objects, run it with make test-docker")
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "moordt-" + hex.EncodeToString(b)
	killed := map[string]string{name + "-ctr": "container", name + "-net": "network", name + "-vol": "volume"}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name+"-ctr").Run()
		_ = exec.Command("docker", "network", "rm", "-f", name+"-net").Run()
		_ = exec.Command("docker", "volume", "rm", "-f", name+"-vol").Run()
	})
	run := startOwner(t, name)
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = run.Wait()

	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- Sweep(context.Background()) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	wantExist(t, killed, false, "the sweeps after the run was killed remove them")
}

func TestARunKilledMidwayLeavesWhatTheNextRunsSweepRemovesAndNothingElse(t *testing.T) {
	if os.Getenv("MOOR_TEST_DOCKER") != "1" {
		t.Skip("MOOR_TEST_DOCKER is not 1: this test makes real Docker objects, run it with make test-docker")
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "moordt-" + hex.EncodeToString(b)
	killed := map[string]string{name + "-ctr": "container", name + "-net": "network", name + "-vol": "volume"}
	kept := map[string]string{name + "-bare": "network", name + "-mine": "network", name + "-elsewhere": "network"}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name+"-ctr").Run()
		_ = exec.Command("docker", "network", "rm", "-f", name+"-net", name+"-bare", name+"-mine", name+"-elsewhere").Run()
		_ = exec.Command("docker", "volume", "rm", "-f", name+"-vol").Run()
	})
	run := startOwner(t, name)

	// A network with no owner label, one of this live run, and one a process on another host owns.
	docker(t, "network", "create", name+"-bare")
	docker(t, Owned([]string{"network", "create", name + "-mine"})...)
	docker(t, "network", "create", "--label", OwnerLabel+"=elsewhere/"+strings.SplitN(owner(), "/", 2)[1], name+"-elsewhere")

	sweep(t)
	wantExist(t, killed, true, "a sweep while its owner runs keeps them")
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = run.Wait()
	wantExist(t, killed, true, "a killed run leaves them, or this test proves nothing")
	sweep(t)
	wantExist(t, killed, false, "the sweep after the run was killed removes them")
	wantExist(t, kept, true, "a sweep never removes an object without the label, of a live owner, or of another host")
}
