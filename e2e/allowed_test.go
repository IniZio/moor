package e2e

import (
	"context"
	"encoding/base64"
	"maps"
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

const (
	uiKitToken = "fake-token-4242-ui-kit"
	// seedSubmodules makes shop-app, whose submodule ui-kit its default branch declares on GitHub, and shop-lib, whose
	// submodule secret-lib GitHub's default branch does not declare. Then it serves them.
	seedSubmodules = `set -e; root=/srv/git/example-org
for r in ui-kit secret-lib shop-app shop-lib; do git init -q --bare -b main $root/$r.git; git -C $root/$r.git config http.receivepack true; done
git config --global user.email seed@example.org; git config --global user.name seed; cd "$(mktemp -d)"
lib() { rm -rf w; git init -q -b main w; echo "$2" > w/$1.txt; echo "Marker $1 agents" > w/AGENTS.md; git -C w add .; git -C w commit -qm seed; git -C w push -q $root/$1.git main; git -C w rev-parse HEAD; }
app() { rm -rf w; git init -q -b main w; printf '[submodule "%s"]\n\tpath = %s\n\turl = ../%s.git\n' $2 $2 $2 > w/.gitmodules
	echo "Marker $1 claude" > w/CLAUDE.md; git -C w add .gitmodules CLAUDE.md; git -C w update-index --add --cacheinfo 160000,$3,$2; git -C w commit -qm seed; git -C w push -q $root/$1.git main; }
app shop-app ui-kit $(lib ui-kit "from the ui kit"); app shop-lib secret-lib $(lib secret-lib secret); exec /gitserver`
)

func basic(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

func startSubmodules(t *testing.T, dir string) repoSource {
	t.Helper()
	gw := strings.TrimSpace(mustRun(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	name := "moorsrc-" + randHex(t, 4)
	mustRun(t, "docker", "run", "-d", "--name", name, "-p", gw+"::80", "-u", "0", "-e", "EXPECT_AUTH="+basic(mintedToken),
		"-e", "REPO_AUTH=example-org/ui-kit.git "+basic(uiKitToken), "-v", gitServerBin(t, dir)+":/gitserver:ro", "--entrypoint", "sh", image("desk"), "-c", seedSubmodules)
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", name) })
	src := repoSource{name: name, addr: strings.TrimSpace(mustRun(t, "docker", "port", name, "80/tcp"))}
	eventually(t, 30*time.Second, "the repositories seeded", func() bool {
		return gitRef(name, "/srv/git/example-org/shop-lib.git", "main") != ""
	})
	return src
}

func (s repoSource) readSettings(doc string) string {
	rule := "  checkout:\n    hosts: [\"" + s.addr + "\"]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow:\n" +
		"      - \"GET|POST /{repo}.git/**\"\n      - \"GET /{allowed}.git/info/refs\"\n      - \"POST /{allowed}.git/git-upload-pack\"\n"
	return strings.Replace(doc, "rules:\n", "rules:\n"+rule, 1)
}

func TestATaskReachesOtherRepositoriesOnlyThroughTheAllowedList(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir, "-repo-token", "ui-kit="+uiKitToken,
		"-installed", "example-org/ui-kit", "-installed", "example-org/secret-lib", "-submodule", "example-org/shop-app=../ui-kit.git")
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "mooral-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSubmodules(t, dir)
	pt.start(t)
	pt.saveSettings(t, src.readSettings(appSettings(fakeURL)), appSecrets(t, keyFile))
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	tasks := personTasks{db: db, svc: task.New(db, clock{}, standinTasks)}
	id := tasks.start(t, "example-org/shop-app")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	box := prefix + "-" + string(id) + "-box"

	t.Run("the submodule is checked out with a read token minted for it alone", func(t *testing.T) { readTokenOnly(t, box, fakeURL) })
	t.Run("a clone off the list is refused with what to do", func(t *testing.T) { cloneOffTheList(t, pt, box, src, id) })
	t.Run("an applied change of the task's spec lets the same run read it", func(t *testing.T) { grantedBySpecChange(t, pt, db, box, src, id) })
	t.Run("a push to the submodule's repository is refused", func(t *testing.T) { pushToSubmoduleRefused(t, box, src) })
	_, err = tasks.svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(id))) == 0 })
	// The machine runs one task at a time, so the second starts once the first is gone.
	t.Run("a checkout whose submodule is off the list notes so and the agent still starts", func(t *testing.T) { checkoutOffTheList(t, pt, tasks, prefix, src) })
}

type personTasks struct {
	db  *store.Store
	svc *task.Service
}

func (p personTasks) start(t *testing.T, path string) domain.TaskID {
	t.Helper()
	id, err := p.db.NextTaskID(context.Background())
	must(t, err)
	_, err = p.svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: domain.RepoPath(path)}, Prompt: "Look around", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	return id
}

func readTokenOnly(t *testing.T, box, fakeURL string) {
	var got string
	eventually(t, 2*time.Minute, "the submodule checked out beside the agent", func() bool {
		got = inBox(t, box, "cat /workspace/shop-app/ui-kit/ui-kit.txt")
		return got == "from the ui kit"
	})
	read := 0
	for _, a := range tokenAsks(t, fakeURL) {
		if len(a.Repositories) == 1 && a.Repositories[0] == "ui-kit" {
			read++
			if a.Permissions["contents"] != "read" || slices.Contains(slices.Collect(maps.Values(a.Permissions)), "write") {
				t.Errorf("the token for ui-kit asked for %v, want read alone", a.Permissions)
			}
		}
	}
	if read == 0 {
		t.Error("no token limited to ui-kit was minted, though the git server takes only that one there")
	}
}

func cloneOffTheList(t *testing.T, pt *portal, box string, src repoSource, id domain.TaskID) {
	out := inBox(t, box, "git clone -q http://"+src.addr+"/example-org/secret-lib.git /tmp/secret-lib 2>&1; echo rc=$?")
	if lines, ok := domain.ForgeRefusalIn(out); strings.HasSuffix(out, "rc=0") || !ok || lines != secretLibRefusal(src.addr) {
		t.Errorf("the clone off the list printed:\n%s", out)
	}
	row := waitBlocked(t, pt, id, src.addr+" GET /example-org/secret-lib.git/info/refs")
	if row.Reason != "forge_not_granted" || row.Detail != "" {
		t.Errorf("the blocked row is %+v", row)
	}
}

// grantedBySpecChange has the stand-in propose read on secret-lib in its task's spec, a person apply it, and the same
// run clone secret-lib through the proxy with no restart.
func grantedBySpecChange(t *testing.T, pt *portal, db *store.Store, box string, src repoSource, id domain.TaskID) {
	desk := strings.TrimSuffix(box, "-box") + "-desk"
	own, err := db.LatestTaskSpec(context.Background(), domain.OwnSpecFile(id))
	must(t, err)
	text := strings.Replace(own.Text, "  forge:\n", "  forge:\n    \"example-org/secret-lib\": [read]\n", 1)
	got := playTools(t, desk, call("propose", map[string]any{"why": "Read secret-lib\n\nThe clone was refused.", "task_spec": text})+"wait moor answer to ask\n"+held, 1)
	wantText(t, "propose", got[0], "^Proposed a change to this task's stored prompt over v1\\. ")
	var asks struct {
		Asks []struct {
			ID int64 `json:"id"`
		} `json:"asks"`
	}
	pt.call(t, "GET", "/api/tasks/"+string(id)+"/asks", nil, &asks)
	if len(asks.Asks) != 1 {
		t.Fatalf("asks %+v, want the proposal", asks)
	}
	if task, err := db.Load(context.Background(), id); err != nil || task.State != domain.Waiting {
		t.Errorf("with only the proposal open the task is %s (%v), want waiting", task.State, err)
	}
	ask := strconv.FormatInt(asks.Asks[0].ID, 10)
	pt.call(t, "POST", "/api/tasks/"+string(id)+"/asks/"+ask+"/answer", map[string]string{"answer": "Apply"}, nil)
	eventually(t, time.Minute, "the stand-in heard the decision", func() bool {
		return strings.Contains(screen(t, pt, id), "standin heard: moor answer to ask "+ask+": Applied: v2 of this task's stored prompt is saved, and this run has its access now: Adds read on example-org/secret-lib. "+
			"Call forge_clone for example-org/secret-lib to check it out at /workspace/secret-lib.")
	})
	eventually(t, time.Minute, "the task running again", taskIs(t, db, id, domain.Running))
	var out string
	eventually(t, 2*time.Minute, "the same run cloned secret-lib", func() bool {
		out = inBox(t, box, "rm -rf /tmp/secret-lib; git clone -q http://"+src.addr+"/example-org/secret-lib.git /tmp/secret-lib 2>&1 && cat /tmp/secret-lib/secret-lib.txt")
		return out == "secret"
	})
}

func pushToSubmoduleRefused(t *testing.T, box string, src repoSource) {
	line := "cd /workspace/shop-app/ui-kit && git config user.email agent@example.org && git config user.name agent && git checkout -q -b tweak && " +
		"echo more >> ui-kit.txt && git commit -qam more && git push -q origin tweak 2>&1; echo rc=$?"
	if out := inBox(t, box, line); strings.HasSuffix(out, "rc=0") || !strings.Contains(out, "403") {
		t.Errorf("the push to ui-kit printed:\n%s", out)
	}
	if got, _ := runCmd("docker", "exec", src.name, "git", "--git-dir", "/srv/git/example-org/ui-kit.git", "rev-parse", "--verify", "-q", "tweak"); strings.TrimSpace(got) != "" {
		t.Error("the refused push landed on the server")
	}
}

// secretLibRefusal is the four lines a free prompt on shop-app or shop-lib meets fetching secret-lib, off its read set,
// from the git server at addr.
func secretLibRefusal(addr string) string {
	return "moor refused git clone http://" + addr + "/example-org/secret-lib.git\n" +
		"repository github.com/example-org/secret-lib: neither the repository settings nor this task give GitHub access on example-org/secret-lib, so it cannot read example-org/secret-lib\n" +
		"Narrowest line: read: [github.com/example-org/secret-lib] in the repository settings\n" +
		"Propose it with the propose tool: call it with no arguments to read the repository settings, then again with why, target repo_spec and edits that set read to its whole new list. " +
		"For push on example-org/secret-lib, propose permissions.forge: {example-org/secret-lib: [read, push]} with target task_spec instead. List every refusal in this task: the refused tool"
}

func checkoutOffTheList(t *testing.T, pt *portal, tasks personTasks, prefix string, src repoSource) {
	lib := tasks.start(t, "example-org/shop-lib")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, tasks.db, lib, domain.Running))
	var notes []string
	eventually(t, 3*time.Minute, "the failed checkout's note", func() bool {
		notes = noteTexts(t, pt, lib)
		return slices.ContainsFunc(notes, func(n string) bool {
			return strings.HasPrefix(n, domain.NoteText(domain.PhaseCheckoutFailed, "shop-lib: ")) && strings.HasSuffix(n, ": "+secretLibRefusal(src.addr))
		})
	})
	_, err := tasks.svc.Cancel(context.Background(), lib)
	must(t, err)
	eventually(t, time.Minute, "the task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(lib))) == 0 })
}

type tokenAsk struct {
	Repositories []string          `json:"repositories"`
	Permissions  map[string]string `json:"permissions"`
}

func tokenAsks(t *testing.T, fakeURL string) []tokenAsk {
	t.Helper()
	var asked []tokenAsk
	getJSON(t, fakeURL+"/_fake/tokens", &asked)
	return asked
}
