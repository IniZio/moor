package docker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// imageHost puts a docker on the PATH that holds the given images, one "repository<TAB>tag<TAB>id<TAB>bytes" row each,
// and whose containers use the given "image id<SPACE>image name" lines; a line "gone" is a container removed between
// the listing and its inspect. An image whose id ends in "rel" carries the
// source label the release pipeline sets. Every call is logged to the returned file, and a removal of an image whose
// name holds "busy" fails.
func imageHost(t *testing.T, images, used []string) (calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	write := func(name string, lines []string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ls, inspect := write("images", images), write("used", used)
	ids := []string{}
	for range used {
		ids = append(ids, "c")
	}
	ps := write("ps", ids)
	script := "#!/bin/sh\necho \"$*\" >> " + calls + "\ncase \"$1 $2\" in\n\"image ls\") cut -f1-3 " + ls + ";;\n\"ps -a\") cat " + ps + ";;\n\"container inspect\") grep -v gone " + inspect + "; if grep -q gone " + inspect + "; then echo 'Error response from daemon: No such container: gone' >&2; exit 1; fi;;\nesac\n" +
		"case \"$1\" in rmi) case \"$2\" in *busy*) echo image is being used >&2; exit 1;; esac;; esac\n" +
		"if [ \"$1 $2\" = \"image inspect\" ]; then shift 2; sep='['; for id; do n=$(awk -F'\\t' -v id=\"$id\" '$3==id{print $4; exit}' " + ls + ")\n" +
		"case \"$id\" in *rel) l='{\"org.opencontainers.image.source\":\"https://github.com/IniZio/moor\"}';; *) l=null;; esac\n" +
		"printf '%s{\"Id\":\"%s\",\"Size\":%s,\"Config\":{\"Labels\":%s}}' \"$sep\" \"$id\" \"$n\" \"$l\"; sep=','; done; echo ']'; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

func row(repo, tag, id, bytes string) string { return repo + "\t" + tag + "\t" + id + "\t" + bytes }

func callsLogged(t *testing.T, calls string) []string {
	t.Helper()
	b, err := os.ReadFile(calls)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func removals(all []string) []string {
	var out []string
	for _, c := range all {
		if strings.HasPrefix(c, "rmi ") {
			out = append(out, c)
		}
	}
	return out
}

const reg = "registry.example.org/"

var named = Images{Box: reg + "box:r2", Desk: reg + "desk:r2", Relay: reg + "relay:r2", Proxy: reg + "proxy:r2"}

func newTidy(t *testing.T, fallback Images) *Docker {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-tidy", Images: fallback})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var release1 = Images{Box: reg + "box:r1", Desk: reg + "desk:r1", Relay: reg + "relay:r1", Proxy: reg + "proxy:r1"}

func toldBefore(t *testing.T, fallback Images, earlier ...Images) *Docker {
	t.Helper()
	d := newTidy(t, fallback)
	for _, im := range earlier {
		d.noteNamed(im)
	}
	return d
}

func TestImagesNamedToThisRunnerBeforeAreRemovedAndNoLocalBuildOfTheSameRepository(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r2", "sha256:b2", "3450000000"), row(reg+"box", "r1", "sha256:b1", "3450000000"), row(reg+"box", "r0", "sha256:b0", "3400000000"),
		row(reg+"box", "other-checkout", "sha256:o1", "3400000000"), row(reg+"desk", "r2", "sha256:d2", "1000000000"), row(reg+"desk", "r1", "sha256:d1", "1000000000"),
		row(reg+"relay", "r1", "sha256:l1", "50000000"), row(reg+"proxy", "r1", "sha256:p1", "60000000"), row(reg+"box-tools", "r1", "sha256:x1", "1000000000"),
		row("<none>", "<none>", "sha256:x6", "1000000000"), row(reg+"box", "<none>", "sha256:x7", "1000000000"), row("postgres", "16", "sha256:x8", "400000000"),
	}, nil)
	got, err := toldBefore(t, Images{}, release1).RemoveOldImages(context.Background(), named, nil)
	if err != nil {
		t.Fatal(err)
	}
	all := callsLogged(t, calls)
	want := []string{"rmi " + reg + "box:r1", "rmi " + reg + "desk:r1", "rmi " + reg + "relay:r1", "rmi " + reg + "proxy:r1"}
	if r := removals(all); !slices.Equal(r, want) {
		t.Fatalf("docker removed %q, want %q", r, want)
	}
	if len(got) != 4 || got[0] != (RemovedImage{Image: reg + "box:r1", Bytes: 3450000000}) {
		t.Fatalf("RemoveOldImages told %+v, want each removed image with its size", got)
	}
	for _, c := range all {
		if strings.Contains(c, "prune") || strings.Contains(c, " -f") || strings.Contains(c, "--force") {
			t.Errorf("docker was called with %q, want no prune and no forced removal", c)
		}
	}
}

func TestARunnerJustStartedRemovesTheReleasedTagsOfTheRepositoriesItIsNamed(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r2", "sha256:b2rel", "3450000000"), row(reg+"box", "r1", "sha256:b1rel", "3450000000"), row(reg+"box", "r0", "sha256:b0rel", "3400000000"),
		row(reg+"box", "other-checkout", "sha256:o1", "3400000000"), row(reg+"box", "<none>", "sha256:x7rel", "1000000000"),
		row(reg+"desk", "r1", "sha256:d1rel", "1000000000"), row(reg+"desk", "busy", "sha256:d0rel", "1000000000"),
		row(reg+"relay", "r1", "sha256:l1rel", "50000000"), row(reg+"proxy", "r1", "sha256:p1rel", "60000000"), row(reg+"proxy", "locked", "sha256:p0rel", "60000000"),
		row(reg+"box-tools", "r1", "sha256:x1rel", "1000000000"), row("moor-warm", "0123456789abcdef", "sha256:w1rel", "5000000000"), row("postgres", "16", "sha256:x8rel", "400000000"),
	}, []string{"sha256:d0rel " + reg + "desk:busy"})
	got, err := newTidy(t, Images{}).RemoveOldImages(context.Background(), named, []string{reg + "proxy:locked"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"rmi " + reg + "box:r1", "rmi " + reg + "box:r0", "rmi " + reg + "desk:r1", "rmi " + reg + "relay:r1", "rmi " + reg + "proxy:r1"}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, want) || len(got) != len(want) {
		t.Fatalf("docker removed %q (told %+v), want %q: the released tags of the named repositories no container uses or lock names", r, got, want)
	}
}

func TestTheReleasedTagsOfTheFallbackRepositoriesAreRemovedToo(t *testing.T) {
	old := "ghcr.example.org/"
	calls := imageHost(t, []string{
		row(old+"box", "f1", "sha256:f1rel", "3450000000"), row(old+"box", "f0", "sha256:f0rel", "3450000000"), row(old+"box", "local", "sha256:fl", "3450000000"),
		row(reg+"box", "r2", "sha256:b2rel", "3450000000"),
	}, nil)
	got, err := newTidy(t, Images{Box: old + "box:f1"}).RemoveOldImages(context.Background(), named, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, []string{"rmi " + old + "box:f0"}) || len(got) != 1 {
		t.Fatalf("docker removed %q, want only the fallback repository's other released tag: the fallback itself stays", r)
	}
}

func TestAContainerRemovedWhileTheImagesAreCheckedEndsNothing(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r1", "sha256:b1rel", "3450000000"), row(reg+"desk", "r1", "sha256:d1rel", "1000000000"),
	}, []string{"sha256:b1rel " + reg + "box:r1", "gone"})
	got, err := newTidy(t, Images{}).RemoveOldImages(context.Background(), named, nil)
	if err != nil {
		t.Fatalf("a container that went away is no error: %v", err)
	}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, []string{"rmi " + reg + "desk:r1"}) || len(got) != 1 {
		t.Fatalf("docker removed %q, want the desk image no container left uses", r)
	}
}

func TestAnImageALiveTasksLockNamesStays(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r1", "sha256:b1", "3450000000"), row(reg+"desk", "r1", "sha256:d1", "1000000000"), row(reg+"relay", "r1", "sha256:l1", "50000000"),
	}, nil)
	got, err := toldBefore(t, Images{}, release1).RemoveOldImages(context.Background(), named, []string{reg + "box:r1", reg + "desk:r1"})
	if err != nil {
		t.Fatal(err)
	}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, []string{"rmi " + reg + "relay:r1"}) || len(got) != 1 {
		t.Fatalf("docker removed %q, want only the relay: the locked Box and desk images stay", r)
	}
}

func TestAnImageAContainerUsesIsKeptByIdAndByNameAndTriedAgainOnTheNextCall(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r1", "sha256:b1", "3450000000"), row(reg+"desk", "r1", "sha256:d1", "1000000000"), row(reg+"relay", "r1", "sha256:l1", "50000000"),
	}, []string{"sha256:b1 sha256:b1", "sha256:zz " + reg + "desk:r1"})
	got, err := toldBefore(t, Images{}, release1).RemoveOldImages(context.Background(), named, nil)
	if err != nil {
		t.Fatalf("a skipped image is no error: %v", err)
	}
	want := []string{"rmi " + reg + "relay:r1"}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, want) || len(got) != 1 {
		t.Fatalf("docker removed %q (told %+v), want %q: the images no container uses", r, got, want)
	}
}

func TestTheFallbackImagesAndAnImageTheKeptOnesAreRetaggedFromAreKept(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r2", "sha256:b2", "3450000000"), row(reg+"box", "stable", "sha256:b2", "3450000000"), row(reg+"box", "fallback", "sha256:f1", "3450000000"),
		row(reg+"desk", "r1", "sha256:d1", "1000000000"),
	}, nil)
	d := toldBefore(t, Images{Box: reg + "box:fallback"}, Images{Box: reg + "box:stable", Desk: reg + "desk:r1"}, Images{Box: reg + "box:fallback"})
	got, err := d.RemoveOldImages(context.Background(), named, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := removals(callsLogged(t, calls)); !slices.Equal(r, []string{"rmi " + reg + "desk:r1"}) || len(got) != 1 {
		t.Fatalf("docker removed %q, want only the desk's old tag: the current Box has a second tag and the fallback Box stays", r)
	}
}

func TestAFailedRemovalIsReportedAndTheOthersAreStillRemoved(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "busy", "sha256:b1", "3450000000"), row(reg+"box", "r0", "sha256:b0", "3450000000"),
	}, nil)
	got, err := toldBefore(t, Images{}, Images{Box: reg + "box:busy"}, Images{Box: reg + "box:r0"}).RemoveOldImages(context.Background(), named, nil)
	if err == nil || !strings.Contains(err.Error(), reg+"box:busy") || !strings.Contains(err.Error(), "being used") {
		t.Fatalf("RemoveOldImages gave %v, want an error that names the image and why", err)
	}
	if len(got) != 1 || got[0].Image != reg+"box:r0" || len(removals(callsLogged(t, calls))) != 2 {
		t.Fatalf("RemoveOldImages told %+v, want the image that went and a try at both", got)
	}
}

func TestNoNamedImageMeansNothingIsRemoved(t *testing.T) {
	calls := imageHost(t, []string{row(reg+"box", "r1", "sha256:b1", "3450000000")}, nil)
	if got, err := newTidy(t, Images{Box: reg + "box:r2"}).RemoveOldImages(context.Background(), Images{}, nil); err != nil || len(got) != 0 {
		t.Fatalf("RemoveOldImages told %+v, %v, want nothing", got, err)
	}
	if r := removals(callsLogged(t, calls)); len(r) != 0 {
		t.Fatalf("docker removed %q though the portal named no image", r)
	}
}
