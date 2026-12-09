package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// poolsHost is a docker out of address pools at a task's egress network; with rmFails its network rm fails.
func poolsHost(t *testing.T, have []string, rmFails bool) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nets"), []byte(strings.Join(append(have, ""), "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	rm := "shift 2; for n; do grep -vx \"$n\" $d/nets > $d/nets.new; mv $d/nets.new $d/nets; done"
	if rmFails {
		rm = "echo 'Error response from daemon: network has active endpoints' >&2; exit 1"
	}
	script := "#!/bin/sh\nd=" + dir + "\necho \"$*\" >> $d/calls\nfor a; do last=$a; done\ncase \"$1 $2\" in\n" +
		"\"network create\") case \"$last\" in *-egress) echo 'Error response from daemon: all predefined address pools have been fully subnetted' >&2; exit 1;; esac; echo \"$last\" >> $d/nets;;\n" +
		"\"network ls\") grep . $d/nets;;\n" +
		"\"network inspect\") echo '[{\"Name\":\"'\"$3\"'\",\"Labels\":{},\"IPAM\":{\"Config\":[{\"Subnet\":\"10.213.0.0/24\"}]}}]';;\n" +
		"\"network rm\") " + rm + ";;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func upT1(t *testing.T) error {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-up"})
	if err != nil {
		t.Fatal(err)
	}
	return d.Up(context.Background(), Spec{
		Key: Key{Task: "t1", Run: 1, Gen: 1}, Portal: "http://portal.test", BoxToken: "b", DeskToken: "d",
		Images: Images{Box: "example.test/box:1", Desk: "example.test/desk:1", Relay: "example.test/relay:1", Proxy: "example.test/proxy:1"},
	})
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
}

func TestAStartThatFailsRemovesTheNetworksItMadeAndReportsWhy(t *testing.T) {
	dir := poolsHost(t, nil, false)
	err := upT1(t)
	if err == nil || !strings.Contains(err.Error(), "fully subnetted") {
		t.Fatalf("up: %v, want the pool error", err)
	}
	if left := readLines(t, filepath.Join(dir, "nets")); len(left) != 0 {
		t.Fatalf("the host still holds %q after the failed start, want nothing", left)
	}
}

func TestAFailedStartKeepsANetworkTheTaskHeldBeforeIt(t *testing.T) {
	dir := poolsHost(t, []string{"moorft-up-t1-inner"}, false)
	if err := upT1(t); err == nil {
		t.Fatal("up succeeded, want the pool error")
	}
	if left := readLines(t, filepath.Join(dir, "nets")); len(left) != 1 || left[0] != "moorft-up-t1-inner" {
		t.Fatalf("the host holds %q, want only the network that was there before the start", left)
	}
}

func TestACleanupThatFailsIsReportedWithTheStartsErrorAndNotRetried(t *testing.T) {
	dir := poolsHost(t, nil, true)
	err := upT1(t)
	if err == nil || !strings.Contains(err.Error(), "fully subnetted") || !strings.Contains(err.Error(), "active endpoints") {
		t.Fatalf("up: %v, want both the pool error and the cleanup's", err)
	}
	rms := 0
	for _, c := range readLines(t, filepath.Join(dir, "calls")) {
		if strings.HasPrefix(c, "network rm") {
			rms++
		}
	}
	if rms != 1 {
		t.Fatalf("network rm ran %d times, want once", rms)
	}
}
