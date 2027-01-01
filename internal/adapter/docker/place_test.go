package docker

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAReaderAPlacementAndABoxShareOneRepositorysTreeAndTheCheckoutWins(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	h := historySource(t)
	key := Key{Task: "pf1", Run: 1, Gen: 1}
	repo := domain.Repo{Host: domain.RepoHost(h.host), Path: "example-org/app"}
	t.Cleanup(func() {
		_ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99})
		_, _ = exec.Command("docker", "volume", "rm", "-f", domain.MirrorVolume(d.cfg.Prefix, DefaultBoxUID, repo)).CombinedOutput()
	})
	if err := d.Up(context.Background(), Spec{Key: key, Portal: readPortal(t, h.host, "example-org/lib"), BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	if use, err := d.FillGitCache(context.Background(), GitFill{Key: key, Repo: repo, URL: h.url}); err != nil || !use.Used() {
		t.Fatalf("fill: %+v, %v", use, err)
	}
	old := Place{Repo: repo, Dir: "app", Commit: h.appOld, Files: []string{"data.txt"}}
	c := Checkout{URL: h.url, Host: h.host, Dir: "app"}
	var wg sync.WaitGroup
	var reader, inBox CheckedOut
	var readerErr, boxErr, placeErr error
	wg.Go(func() { _, placeErr = d.Place(context.Background(), key, Images{}, old) })
	wg.Go(func() { reader, readerErr = d.ReaderCheckout(context.Background(), key, Images{}, c) })
	wg.Go(func() { inBox, boxErr = d.Checkout(context.Background(), key.Task, domain.MainBox, c) })
	wg.Wait()
	if placeErr != nil || readerErr != nil || boxErr != nil || reader.Head != h.appTip || inBox.Head != h.appTip || reader.What != inBox.What {
		t.Fatalf("the placement gave %v, the reader %+v, %v and the Box %+v, %v, want both at the tip %s", placeErr, reader, readerErr, inBox, boxErr, h.appTip)
	}
	again, err := d.Place(context.Background(), key, Images{}, old)
	if err != nil || again != h.appTip {
		t.Fatalf("a placement after the checkout gave %q, %v, want the checked-out tip %s", again, err, h.appTip)
	}
	box := d.name(key.Task, string(Box))
	if text := sh(t, "docker", "exec", box, "cat", "/workspace/app/data.txt", "/workspace/app/lib/lib.txt", "/workspace/.moor-imports/app"); text != "second app text\nsecond lib text\n/workspace/app/data.txt" {
		t.Fatalf("the work tree holds %q, want the tip's text over the first commit's placed one", text)
	}
}

func TestPlaceWritesTheFilesTheMirrorHoldsAndListsThemForTheHarness(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	h := historySource(t)
	key := Key{Task: "pf2", Run: 1, Gen: 1}
	repo := domain.Repo{Host: domain.RepoHost(h.host), Path: "example-org/app"}
	t.Cleanup(func() {
		_ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99})
		_, _ = exec.Command("docker", "volume", "rm", "-f", domain.MirrorVolume(d.cfg.Prefix, DefaultBoxUID, repo)).CombinedOutput()
	})
	if err := d.Up(context.Background(), Spec{Key: key, Portal: readPortal(t, h.host, "example-org/lib"), BoxToken: "box.t", DeskToken: "desk.t", NoBox: true}); err != nil {
		t.Fatal(err)
	}
	if use, err := d.FillGitCache(context.Background(), GitFill{Key: key, Repo: repo, URL: h.url}); err != nil || !use.Used() {
		t.Fatalf("fill: %+v, %v", use, err)
	}
	head, err := d.Place(context.Background(), key, Images{}, Place{Repo: repo, Dir: "app", Files: []string{"data.txt", "CLAUDE.md"}})
	if err != nil || head != h.appTip {
		t.Fatalf("place gave %q, %v, want the tip %s", head, err, h.appTip)
	}
	desk := d.name(key.Task, string(Desk))
	if text := sh(t, "docker", "exec", desk, "cat", "/workspace/app/data.txt", "/workspace/.moor-imports/app"); text != "second app text\n/workspace/app/data.txt" {
		t.Fatalf("the desk reads %q", text)
	}
	if head, err := d.Place(context.Background(), key, Images{}, Place{Repo: repo, Dir: "fork", Commit: strings.Repeat("e", 40), Files: []string{"data.txt"}}); err != nil || head != "" {
		t.Fatalf("a commit the mirror lacks placed %q, %v, want nothing", head, err)
	}
}
