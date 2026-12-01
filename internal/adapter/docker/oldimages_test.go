package docker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// imageHost puts a docker on the PATH that holds the given images, one "repository<TAB>tag<TAB>id<TAB>size" row each,
// and whose containers use the given "image id<SPACE>image name" lines. Every call is logged to the returned file, and a
// removal of an image whose name holds "busy" fails.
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
	script := "#!/bin/sh\necho \"$*\" >> " + calls + "\ncase \"$1 $2\" in\n\"image ls\") cat " + ls + ";;\n\"ps -a\") cat " + ps + ";;\n\"container inspect\") cat " + inspect + ";;\nesac\n" +
		"case \"$1\" in rmi) case \"$2\" in *busy*) echo image is being used >&2; exit 1;; esac;; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

func row(repo, tag, id, size string) string { return repo + "\t" + tag + "\t" + id + "\t" + size }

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

// release1 is the release the portal named before named.
var release1 = Images{Box: reg + "box:r1", Desk: reg + "desk:r1", Relay: reg + "relay:r1", Proxy: reg + "proxy:r1"}

// toldBefore is a runner the portal named each of earlier to, in order, before the call under test.
func toldBefore(t *testing.T, fallback Images, earlier ...Images) *Docker {
	t.Helper()
	d := newTidy(t, fallback)
	for _, im := range earlier {
		d.noteNamed(im)
	}
	return d
}

func TestOnlyImagesNamedToThisRunnerBeforeAreRemovedNeverAnotherTagOfTheSameRepository(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r2", "sha256:b2", "3.45GB"), row(reg+"box", "r1", "sha256:b1", "3.45GB"), row(reg+"box", "r0", "sha256:b0", "3.4GB"),
		row(reg+"box", "other-checkout", "sha256:o1", "3.4GB"), row(reg+"desk", "r2", "sha256:d2", "1GB"), row(reg+"desk", "r1", "sha256:d1", "1GB"),
		row(reg+"relay", "r1", "sha256:l1", "50MB"), row(reg+"proxy", "r1", "sha256:p1", "60MB"), row(reg+"box-tools", "r1", "sha256:x1", "1GB"),
		row("<none>", "<none>", "sha256:x6", "1GB"), row(reg+"box", "<none>", "sha256:x7", "1GB"), row("postgres", "16", "sha256:x8", "400MB"),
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
	if len(got) != 4 || got[0] != (RemovedImage{Image: reg + "box:r1", Size: "3.45GB"}) {
		t.Fatalf("RemoveOldImages told %+v, want each removed image with its size", got)
	}
	for _, c := range all {
		if strings.Contains(c, "prune") || strings.Contains(c, " -f") || strings.Contains(c, "--force") {
			t.Errorf("docker was called with %q, want no prune and no forced removal", c)
		}
	}
}

func TestAnImageALiveTasksLockNamesStays(t *testing.T) {
	calls := imageHost(t, []string{
		row(reg+"box", "r1", "sha256:b1", "3.45GB"), row(reg+"desk", "r1", "sha256:d1", "1GB"), row(reg+"relay", "r1", "sha256:l1", "50MB"),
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
		row(reg+"box", "r1", "sha256:b1", "3.45GB"), row(reg+"desk", "r1", "sha256:d1", "1GB"), row(reg+"relay", "r1", "sha256:l1", "50MB"),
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
		row(reg+"box", "r2", "sha256:b2", "3.45GB"), row(reg+"box", "stable", "sha256:b2", "3.45GB"), row(reg+"box", "fallback", "sha256:f1", "3.45GB"),
		row(reg+"desk", "r1", "sha256:d1", "1GB"),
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
		row(reg+"box", "busy", "sha256:b1", "3.45GB"), row(reg+"box", "r0", "sha256:b0", "3.45GB"),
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
	calls := imageHost(t, []string{row(reg+"box", "r1", "sha256:b1", "3.45GB")}, nil)
	if got, err := newTidy(t, Images{Box: reg + "box:r2"}).RemoveOldImages(context.Background(), Images{}, nil); err != nil || len(got) != 0 {
		t.Fatalf("RemoveOldImages told %+v, %v, want nothing", got, err)
	}
	if r := removals(callsLogged(t, calls)); len(r) != 0 {
		t.Fatalf("docker removed %q though the portal named no image", r)
	}
}
