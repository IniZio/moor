package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStepsThatNeedNothingFromEachOtherRunAtTheSameTime(t *testing.T) {
	meet := func(mine, theirs chan struct{}) func(context.Context) error {
		return func(context.Context) error {
			close(mine)
			select {
			case <-theirs:
				return nil
			case <-time.After(10 * time.Second):
				return errors.New("the other step never began")
			}
		}
	}
	a, b := make(chan struct{}), make(chan struct{})
	var after atomic.Bool
	steps := []step{
		{name: "a", run: meet(a, b)},
		{name: "b", run: meet(b, a)},
		{name: "c", needs: []string{"a", "b"}, run: func(context.Context) error {
			select {
			case <-a:
			default:
				return errors.New("c ran before a")
			}
			after.Store(true)
			return nil
		}},
	}
	if err := runSteps(context.Background(), steps); err != nil {
		t.Fatal(err)
	}
	if !after.Load() {
		t.Fatal("the step that needs a and b never ran")
	}
}

func TestAFailedStepLeavesOutWhatNeedsItAndWaitsForTheStepsUnderWay(t *testing.T) {
	boom := errors.New("boom")
	began, finished := make(chan struct{}), make(chan struct{})
	var ran atomic.Bool
	steps := []step{
		{name: "slow", run: func(context.Context) error {
			close(began)
			time.Sleep(200 * time.Millisecond)
			close(finished)
			return nil
		}},
		{name: "bad", run: func(context.Context) error {
			<-began
			return boom
		}},
		{name: "after", needs: []string{"bad"}, run: func(context.Context) error { ran.Store(true); return nil }},
	}
	if err := runSteps(context.Background(), steps); !errors.Is(err, boom) {
		t.Fatalf("runSteps gave %v, want the failure of bad", err)
	}
	select {
	case <-finished:
	default:
		t.Fatal("runSteps returned while a step was still under way, so what it made would not be there to remove")
	}
	if ran.Load() {
		t.Fatal("a step ran after the step it needs failed")
	}
}

func TestAnEndedContextStopsTheStepsUnderWayAndRunsNoOtherStep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	began := make(chan struct{})
	var ran atomic.Bool
	steps := []step{
		{name: "waiting", run: func(ctx context.Context) error {
			close(began)
			<-ctx.Done()
			return ctx.Err()
		}},
		{name: "next", needs: []string{"waiting"}, run: func(context.Context) error { ran.Store(true); return nil }},
	}
	go func() {
		<-began
		cancel()
	}()
	if err := runSteps(ctx, steps); !errors.Is(err, context.Canceled) {
		t.Fatalf("runSteps gave %v, want the context's end", err)
	}
	if ran.Load() {
		t.Fatal("a step ran after the context ended")
	}
}

func TestAPartStartsAfterTheStartsOfThePartsItDials(t *testing.T) {
	all := Spec{BoxName: "work"}.parts()
	for part, want := range map[Part][]string{
		BoxProxy:   nil,
		Relay:      {"boxproxy start"},
		"box-work": {"boxproxy start", "relay start"},
		DeskProxy:  nil,
		Desk:       {"deskproxy start"},
	} {
		if got := upstreamStarts(all, part); !slices.Equal(got, want) {
			t.Errorf("%s starts after %q, want %q", part, got, want)
		}
	}
	if got := upstreamStarts([]Part{Desk, Relay}, Desk); len(got) != 0 {
		t.Errorf("a desk started without its proxy waits for %q, want nothing, as a proxy that runs is not started", got)
	}
}

// orderedDocker puts a docker on the PATH that logs each call and answers what a start reads. A create waits until three
// creates are under way, the ones that need no certificate, or fails after 20 s, so a start that makes its containers one
// after another fails.
func orderedDocker(t *testing.T) (logFile string) {
	t.Helper()
	dir := t.TempDir()
	logFile = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> " + logFile + "\n" +
		"case \"$1 $2\" in\n" +
		"\"network inspect\") echo '[{\"Name\":\"'\"$3\"'\",\"Labels\":{},\"IPAM\":{\"Config\":[{\"Subnet\":\"10.213.0.0/24\"}]}}]';;\n" +
		"\"volume inspect\") echo '[{\"Name\":\"'\"$3\"'\",\"Labels\":{}}]';;\n" +
		"\"info --format\") echo 16000000000;;\n" +
		"\"create --name\") end=$(($(date +%s) + 20)); while [ \"$(grep -c '^create ' " + logFile + ")\" -lt 3 ] && [ $(date +%s) -lt $end ]; do sleep 0.02; done\n" +
		"[ \"$(grep -c '^create ' " + logFile + ")\" -ge 3 ] || { echo the creates did not run together >&2; exit 1; };;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logFile
}

func TestAStartMakesItsContainersTogetherAndStartsEachAfterTheSetupAndItsUpstream(t *testing.T) {
	logFile := orderedDocker(t)
	d, err := New(Config{Prefix: "moorft-ord"})
	if err != nil {
		t.Fatal(err)
	}
	err = d.Up(context.Background(), Spec{
		Key: Key{Task: "t1", Run: 1, Gen: 1}, Portal: "http://portal.test", BoxToken: "b", DeskToken: "d",
		Images: Images{Box: "example.test/box:1", Desk: "example.test/desk:1", Relay: "example.test/relay:1", Proxy: "example.test/proxy:1"},
	})
	if err != nil {
		t.Fatalf("up: %v", err)
	}
	assertStartOrder(t, readLines(t, logFile))
}

// assertStartOrder fails the test unless every part was made before it was started, no part started before the volumes'
// setup ran, the Box and desk were made after the start of the proxy that writes the certificate they trust, and each part
// started after the parts it dials.
func assertStartOrder(t *testing.T, calls []string) {
	t.Helper()
	name := func(p Part) string { return "moorft-ord-t1-" + string(p) }
	var before [][2]string
	for _, p := range parts {
		before = append(before, [2]string{"run --rm", "start " + name(p)}, [2]string{"create --name " + name(p), "start " + name(p)})
	}
	before = append(before, [2]string{"start " + name(BoxProxy), "create --name " + name(Box)}, [2]string{"start " + name(DeskProxy), "create --name " + name(Desk)})
	for part, up := range map[Part][]Part{Relay: {BoxProxy}, Box: {BoxProxy, Relay}, Desk: {DeskProxy}} {
		for _, u := range up {
			before = append(before, [2]string{"start " + name(u), "start " + name(part)})
		}
	}
	at := func(prefix string) int {
		i := slices.IndexFunc(calls, func(c string) bool { return c == prefix || strings.HasPrefix(c, prefix+" ") })
		if i < 0 {
			t.Fatalf("docker was not called with %q in %q", prefix, calls)
		}
		return i
	}
	for _, b := range before {
		if at(b[0]) > at(b[1]) {
			t.Errorf("%q came after %q, want it first", b[0], b[1])
		}
	}
}
