package docker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// claimHost is a docker on which every command works. It lists the containers of cs, a JSON array of inspected
// containers, and the networks named in nets, and records each call as a line of $dir/calls.
func claimHost(t *testing.T, cs string, nets ...string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cs.json"), []byte(cs), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := ""
	if cs != "[]" {
		ids = "echo id1"
	}
	script := "#!/bin/sh\nd=" + dir + "\necho \"$*\" >> $d/calls\ncase \"$1 $2\" in\n" +
		"\"ps -a\") " + ids + ";;\n" +
		"\"container inspect\") cat $d/cs.json;;\n" +
		"\"network ls\") printf '" + strings.Join(append(nets, ""), "\\n") + "';;\n" +
		"\"network inspect\") shift 2; sep=''; printf '['; for n; do printf '%s{\"Name\":\"%s\",\"Labels\":{\"moor.proxy-pass\":\"p\"},\"IPAM\":{\"Config\":[{\"Subnet\":\"10.212.0.0/28\"}]}}' \"$sep\" \"$n\"; sep=,; done; echo ']';;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string { return readLines(t, filepath.Join(dir, "calls")) }
}

func claimSpec(in string) Spec {
	return Spec{
		Key: Key{Task: "t1", Run: 1, Gen: 1}, Portal: "http://portal.test", BoxToken: "b", DeskToken: "d", NoBox: true, In: domain.TaskID(in),
		Images: Images{Box: "example.test/box:1", Desk: "example.test/desk:1", Relay: "example.test/relay:1", Proxy: "example.test/proxy:1"},
	}
}

func upIn(t *testing.T, s Spec) {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-in"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Up(context.Background(), s); err != nil {
		t.Fatalf("up: %v", err)
	}
}

func callsLike(calls []string, prefix string) []string {
	return slices.DeleteFunc(slices.Clone(calls), func(c string) bool { return !strings.HasPrefix(c, prefix) })
}

func TestALaunchInAHeldBoxMakesTheDeskAloneOnTheBoxsNetworkAndWorkTree(t *testing.T) {
	calls := claimHost(t, "[]")
	upIn(t, claimSpec("box-b1"))
	got := calls()
	made := callsLike(got, "create --name ")
	if len(made) != 2 || !strings.HasPrefix(made[0], "create --name moorft-in-t1-deskproxy ") || !strings.HasPrefix(made[1], "create --name moorft-in-t1-desk ") {
		t.Fatalf("the launch made %q, want the desk proxy and the desk alone", made)
	}
	for _, want := range []string{
		"--label moor.in=box-b1", "HARNESS_BOX_SSH=rootless@moorft-in-box-b1-box", "NO_PROXY=moorft-in-box-b1-box,",
		"-v moorft-in-box-b1-workspace:/workspace", "-v moorft-in-box-b1-keys:/keys:ro", "-v moorft-in-box-b1-share:/share",
		"-v moorft-in-box-b1-skills:/skills", "-v moorft-in-t1-desk:/desk", "-v moorft-in-t1-deskca:/ca:ro",
	} {
		if !strings.Contains(made[1], want) {
			t.Errorf("the desk is made without %q: %s", want, made[1])
		}
	}
	if !slices.Contains(got, "network connect moorft-in-box-b1-inner moorft-in-t1-desk") {
		t.Errorf("the desk joined no held inner network: %q", callsLike(got, "network connect"))
	}
	wantOwnObjectsOnly(t, got)
}

// wantOwnObjectsOnly checks a launch in box-b1 made and set up no network or volume but its own desk's.
func wantOwnObjectsOnly(t *testing.T, got []string) {
	t.Helper()
	own := []string{"moorft-in-t1-desknet", "moorft-in-t1-egress", "moorft-in-t1-desk", "moorft-in-t1-deskca"}
	for _, c := range append(callsLike(got, "network create"), callsLike(got, "volume create")...) {
		if f := strings.Fields(c); !slices.Contains(own, f[len(f)-1]) {
			t.Errorf("the launch made %q, want only %q", f[len(f)-1], own)
		}
	}
	for _, c := range callsLike(got, "run --rm --name moorft-in-t1-init") {
		if strings.Contains(c, "box-b1") || strings.Contains(c, "t1-keys") || strings.Contains(c, "t1-workspace") {
			t.Errorf("the volume setup mounts what is not the launch's own: %s", c)
		}
	}
}

// inDesk is a launch in the held Box box-b1 as the host lists it: its desk proxy and desk, both running and labelled.
const inDesk = `[{"Name":"/moorft-in-t1-deskproxy","Config":{"Labels":{"moor.part":"deskproxy","moor.task":"t1","moor.run":"1","moor.gen":"1","moor.in":"box-b1"}},"State":{"Status":"running","Running":true}},
{"Name":"/moorft-in-t1-desk","Config":{"Labels":{"moor.part":"desk","moor.task":"t1","moor.run":"1","moor.gen":"1","moor.in":"box-b1"}},"State":{"Status":"running","Running":true}}]`

func TestAStartWithoutInJoinsTheLaunchItsDeskWasMadeIn(t *testing.T) {
	calls := claimHost(t, inDesk, "moorft-in-t1-desknet", "moorft-in-t1-egress")
	upIn(t, claimSpec(""))
	got := calls()
	if made := append(callsLike(got, "create --name"), callsLike(got, "network create")...); len(made) != 0 {
		t.Errorf("a repeated start made %q, want it to join the launch in the held Box", made)
	}
	if rm := callsLike(got, "rm -f moorft-in-t1-desk"); len(rm) != 0 {
		t.Errorf("a repeated start removed %q", rm)
	}
}

func TestMissingExpectsWhatTheLaunchWasStartedAs(t *testing.T) {
	part := func(p Part, in string) Container { return Container{Part: p, In: domain.TaskID(in)} }
	for _, c := range []struct {
		name string
		have []Container
		want []Part
	}{
		{"a healthy launch in a held Box", []Container{part(DeskProxy, "box-b1"), part(Desk, "box-b1")}, nil},
		{"a launch in a held Box whose desk is gone", []Container{part(DeskProxy, "box-b1")}, []Part{Desk}},
		{"an ordinary task", []Container{part(BoxProxy, ""), part(Relay, ""), part(DeskProxy, ""), part(Desk, "")}, nil},
		{"an ordinary task whose relay is gone", []Container{part(BoxProxy, ""), part(DeskProxy, ""), part(Desk, "")}, []Part{Relay}},
		{"a held Box", []Container{part(BoxProxy, ""), part(Relay, ""), part(Box, "")}, []Part{DeskProxy, Desk}},
	} {
		if got := (Task{Containers: c.have}).Missing(); !slices.Equal(got, c.want) {
			t.Errorf("%s: missing %v, want %v", c.name, got, c.want)
		}
	}
}
