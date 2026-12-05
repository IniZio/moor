package main

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// withStore gives a replica a blob store of its own, which takes a PUT only with the bytes it declared.
func withStore(t *testing.T) func(*config) {
	t.Helper()
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	return func(c *config) { c.blobStore, c.keepWindow = store, time.Hour }
}

func twoFiles(m *machineRig, shot string) {
	m.host.Put("/share/page/index.html", `<h1>Run</h1><img src="shots/home.png">`)
	m.host.Put("/share/page/shots/home.png", shot)
}

var publishedLine = regexp.MustCompile(`^Published version (\d+) of this task's result, (\d+) files?: (\S+)\nThe task is \w+\.\n$`)

// publishVia calls the publish tool on the replica at addr as the task's desk, and gives the version and address it
// answered.
func publishVia(t *testing.T, addr, id, token string, args map[string]any) (version, address string) {
	t.Helper()
	text, isErr := callBoxTool(t, addr, id, token, "publish", args)
	got := publishedLine.FindStringSubmatch(text)
	if isErr || got == nil {
		t.Fatalf("publish answered %q (error %v)", text, isErr)
	}
	return got[1], got[3]
}

func TestThePublishToolMakesAVersionOfTheDesksFilesAndItsPageServesBoth(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	token := p.taskToken(string(id))
	twoFiles(m, "PNG one")
	args := map[string]any{"path": "/share/page", "line": "Two files"}
	n, address := publishVia(t, p.addr, string(id), token, args)
	if n != "1" || address != "http://"+p.addr+"/results/"+string(id)+"/1" {
		t.Fatalf("published version %s at %s", n, address)
	}
	res := p.do(get("Mia", "/results/"+string(id)+"/1"))
	if res.code != http.StatusSeeOther {
		t.Fatalf("open version 1: %d %s", res.code, res.body)
	}
	entry, err := url.Parse(res.header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	p.do(get("", entry.Path)).has(t, http.StatusOK, `<img src="shots/home.png">`)
	sibling := entry.Path[:len(entry.Path)-len("index.html")] + "shots/home.png"
	if got := p.do(get("", sibling)); got.code != http.StatusOK || got.body != "PNG one" {
		t.Fatalf("the picture: %d %q", got.code, got.body)
	}
	if again, _ := publishVia(t, p.addr, string(id), token, args); again != "1" {
		t.Errorf("the same files and line again made version %s, want version 1 again", again)
	}
	twoFiles(m, "PNG two")
	if next, _ := publishVia(t, p.addr, string(id), token, args); next != "2" {
		t.Errorf("a changed picture made version %s, want 2", next)
	}
}

func TestThePublishToolCalledOnAReplicaWithoutTheLinkPublishesThroughTheOneWithIt(t *testing.T) {
	dsn := pgtest.SchemaDSN(t)
	store := withStore(t)
	p := startReplica(t, dsn, "127.0.0.1:0", store)
	id, m := runningTask(t, p)
	desk := startReplica(t, dsn, "127.0.0.1:0", store)
	twoFiles(m, "PNG")
	n, _ := publishVia(t, desk.addr, string(id), p.taskToken(string(id)), map[string]any{"path": "/share/page/", "line": "Two files"})
	if n != "1" {
		t.Errorf("published version %s, want 1", n)
	}
}

func TestThePublishToolSaysPlainlyWhyItPublishedNothing(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	token := p.taskToken(string(id))
	m.host.Put("/share/empty/", "")
	m.host.Put("/share/shots/home.png", "PNG")
	m.host.Put("/share/one.html", "<p>one</p>")
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"no files":       {map[string]any{"path": "/share/empty", "line": "x"}, "/share/empty holds no files to publish\n"},
		"no entry":       {map[string]any{"path": "/share/shots", "line": "x"}, "/share/shots holds no index.html: name the page to open as entry, a path inside the folder\n"},
		"entry missing":  {map[string]any{"path": "/share/shots", "line": "x", "entry": "page.html"}, "/share/shots holds no page.html: name the page to open as entry, a path inside the folder\n"},
		"not the share":  {map[string]any{"path": "/etc/passwd", "line": "x"}, "/etc/passwd is not below /share\n"},
		"blank line":     {map[string]any{"path": "/share/one.html", "line": " "}, "a result needs one line, under 500 bytes, that says how it went\n"},
		"two lines":      {map[string]any{"path": "/share/one.html", "line": "a\nb"}, "a result needs one line, under 500 bytes, that says how it went\n"},
		"no such folder": {map[string]any{"path": "/share/none", "line": "x"}, "there is nothing at /share/none on the desk\n"},
	} {
		text, isErr := callBoxTool(t, p.addr, string(id), token, "publish", c.args)
		if !isErr || text != c.want {
			t.Errorf("%s: %q (error %v), want %q", name, text, isErr, c.want)
		}
	}
	if n, _ := publishVia(t, p.addr, string(id), token, map[string]any{"path": "/share/one.html", "line": "One page"}); n != "1" {
		t.Errorf("the single file made version %s, want 1", n)
	}
}

func TestThePublishToolOnAPortalWithNoBlobStoreRefusesAndKeepsTheCommand(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	id, m := runningTask(t, p)
	twoFiles(m, "PNG")
	text, isErr := callBoxTool(t, p.addr, string(id), p.taskToken(string(id)), "publish", map[string]any{"path": "/share/page", "line": "Two files"})
	want := "this portal has no blob store for published files, so the publish tool cannot keep them. Publish one self-contained page with the publish command instead.\n"
	if !isErr || text != want {
		t.Errorf("%q (error %v), want %q", text, isErr, want)
	}
}

func runningReviewed(t *testing.T, p *replica) (domain.TaskID, *machineRig) {
	t.Helper()
	p.withRepos()
	svc, db := p.tasks()
	id, err := db.NextTaskID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: shopWeb, Prompt: "Fix the checkout", ReviewPrompt: "Check your page", By: "Mia"}); err != nil {
		t.Fatal(err)
	}
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	return id, m
}

func TestTheSameFilesPublishedAgainAfterTheReviewTurnAreTheVersionItAsksFor(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningReviewed(t, p)
	token := p.taskToken(string(id))
	twoFiles(m, "PNG")
	args := map[string]any{"path": "/share/page", "line": "Two files"}
	if n, _ := publishVia(t, p.addr, string(id), token, args); n != "1" {
		t.Fatalf("published version %s, want 1", n)
	}
	_, db := p.tasks()
	eventually(t, "the review turn sent", func() bool {
		sent, err := db.HasNote(context.Background(), id, domain.PhaseReview)
		return err == nil && sent
	})
	if n, _ := publishVia(t, p.addr, string(id), token, args); n != "2" {
		t.Errorf("the same files after the review turn made version %s, want 2", n)
	}
	eventually(t, "the task done", stateIs(t, db, id, domain.Done))
}
