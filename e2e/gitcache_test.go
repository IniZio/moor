package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// seedLarge serves a repository whose tip holds 1.2 MB of random files, with partial clones allowed as a forge does.
const seedLarge = `set -e; r=` + sourceRepo + `; git init -q --bare -b main $r; git -C $r config uploadpack.allowFilter true
d=$(mktemp -d); cd "$d"; git init -q -b main; git config user.email seed@example.org; git config user.name seed
for i in 1 2 3; do head -c 400000 /dev/urandom > big$i.bin; done; git add .; git commit -qm seed
head -c 400000 /dev/urandom > big1.bin; git commit -qam second
git push -q $r main main:refs/pull/7/head; exec /gitserver`

var servedBytes = regexp.MustCompile(`served method=\S+ path=\S+ bytes=(\d+)`)

// served is the bytes the source has sent since it started, from its log.
func (s repoSource) served(t *testing.T) int64 {
	t.Helper()
	out, _ := runCmd("docker", "logs", s.name)
	var n int64
	for _, m := range servedBytes.FindAllStringSubmatch(out, -1) {
		b, _ := strconv.ParseInt(m[1], 10, 64)
		n += b
	}
	return n
}

func TestASecondStartReusesTheGitMirrorAndABrokenOneIsShownRemovedAndFilledAgain(t *testing.T) {
	dockerTest(t)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "a.yaml"), []byte("name: a\non:\n  workflow_dispatch:\nprompt: p\n"), 0o644))
	pt := &portal{bin: build(t, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	pt.start(t)
	prefix := "moorgc-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSeeded(t, dir, gitKey, seedLarge)
	before := src.served(t)
	first, svc, db, _ := startedFrom(t, pt, dir, src, runnerFlags{bin: build(t, "cmd/runner"), prefix: prefix})
	g := &cacheRun{t: t, pt: pt, src: src, svc: svc, db: db, prefix: prefix}

	firstBytes := g.ran(first, before)
	g.lineIs(first, "Git cache: first fill.")
	secondBytes := g.ran(g.start(), src.served(t))
	g.lineIs(g.last, "Git cache: hit.")
	t.Logf("the source served %d bytes for the first start and %d for the second", firstBytes, secondBytes)
	if secondBytes >= firstBytes/4 {
		t.Errorf("the second start made the source send %d bytes, the first %d: want the mirror to spare most of it", secondBytes, firstBytes)
	}

	uid := boxUID(t)
	vol := domain.MirrorVolume(prefix, uid, domain.Repo{Host: "github.com", Path: "example-org/shop-web"})
	mustRun(t, "docker", "run", "--rm", "--user", uid, "--network", "none", "-v", vol+":/m", "--entrypoint", "sh", image("box"), "-c",
		`p=$(ls -S /m/objects/pack/*.pack | head -1); chmod u+w "$p"; truncate -s $(( $(stat -c %s "$p") / 2 )) "$p"`)
	g.ran(g.start(), src.served(t))
	page := g.lineIs(g.last, "Git cache: broken.")
	t.Logf("with a truncated pack the Run page says: %s", page)
	if !strings.Contains(page, "will be removed and filled again") {
		t.Errorf("the broken mirror's line gives no reason or next step: %s", page)
	}
	refill := g.ran(g.start(), src.served(t))
	g.lineIs(g.last, "Git cache: first fill.")
	t.Logf("the start after the broken mirror made the source send %d bytes, filling it again", refill)
}

// cacheRun starts tasks one after another on one repository and reads their Run pages.
type cacheRun struct {
	t      *testing.T
	pt     *portal
	src    repoSource
	svc    *task.Service
	db     *store.Store
	prefix string
	last   domain.TaskID
}

func (g *cacheRun) start() domain.TaskID {
	g.t.Helper()
	id, err := g.db.NextTaskID(context.Background())
	must(g.t, err)
	_, err = g.svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Fix the checkout", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(g.t, err)
	g.last = id
	return id
}

// ran waits for the task to run, gives what the source served for its start since from, and cancels it.
func (g *cacheRun) ran(id domain.TaskID, from int64) int64 {
	g.t.Helper()
	g.last = id
	eventually(g.t, 3*time.Minute, "the task running", taskIs(g.t, g.db, id, domain.Running))
	checkedOutBeside(g.t, g.db, id)
	served := g.src.served(g.t) - from
	_, err := g.svc.Cancel(context.Background(), id)
	must(g.t, err)
	eventually(g.t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(g.t, g.prefix)) == 0 })
	return served
}

// lineIs fails the test unless the task's Run page shows a git cache line starting with want, and gives that line.
func (g *cacheRun) lineIs(id domain.TaskID, want string) string {
	g.t.Helper()
	var line string
	for end := time.Now().Add(30 * time.Second); line == "" && time.Now().Before(end); time.Sleep(time.Second) {
		page := g.setupPage(id)
		if at := strings.Index(page, "Git cache: "); at >= 0 {
			line, _, _ = strings.Cut(page[at:], "<")
		}
	}
	if line == "" {
		g.t.Fatalf("task %s's Run page shows no git cache line; its notes: %q", id, g.notes(id))
	}
	if !strings.HasPrefix(line, want) {
		g.t.Fatalf("task %s's Run page says %q, want %q", id, line, want)
	}
	return line
}

// setupPage is the Set up part of the task's Run page as the signed-in person Mia sees it.
func (g *cacheRun) setupPage(id domain.TaskID) string {
	g.t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+g.pt.addr+"/tasks/"+string(id)+"/setup", nil)
	must(g.t, err)
	req.Header.Set(userHeader, "Mia")
	resp, err := http.DefaultClient.Do(req)
	must(g.t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func (g *cacheRun) notes(id domain.TaskID) []string {
	g.t.Helper()
	return taskNotes(g.t, g.db, id)
}

func taskNotes(t *testing.T, db *store.Store, id domain.TaskID) []string {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	var out []string
	for _, r := range rows {
		if r.Kind == domain.KindNote {
			var n domain.NoteData
			must(t, json.Unmarshal(r.Data, &n))
			out = append(out, n.Text)
		}
	}
	return out
}

// checkedOutBeside waits for the checkout beside the task's session to say how it used the git cache.
func checkedOutBeside(t *testing.T, db *store.Store, id domain.TaskID) {
	t.Helper()
	eventually(t, 3*time.Minute, "the checkout beside the session", func() bool {
		return slices.ContainsFunc(taskNotes(t, db, id), func(n string) bool { return strings.HasPrefix(n, domain.PhaseGitCache+": ") })
	})
}
