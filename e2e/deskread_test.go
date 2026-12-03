package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A desk with no Box answers reads itself: no Box start, no ssh. A command that is not a read asks the portal for
// the Box once, naming itself as the reason.
func TestReadsRunOnTheDeskAndOnlyOtherCommandsAskForTheBox(t *testing.T) {
	dockerTest(t)
	var mu sync.Mutex
	var reasons, verdicts []string
	gw, _, err := net.SplitHostPort(gatewayAddr(t))
	must(t, err)
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	must(t, err)
	addr := ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Reason, Line string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		reasons, verdicts = append(reasons, r.URL.Path+" "+in.Reason), append(verdicts, in.Line)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"box":"started"}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	desk := "deskread-" + randHex(t, 4)
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", desk) })
	mustRun(t, "docker", "run", "-d", "--name", desk, "-e", "MOOR_PORTAL=http://"+addr, "-e", "MOOR_TASK=7",
		"-e", "MOOR_TASK_TOKEN=task.secret", "-e", "HARNESS_BOX_SSH=node@127.0.0.1", image("desk"))
	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "mkdir -p /desk/log /share/tmp && cd /workspace && git init -q -b main && "+
		"printf 'shop\\nx marks\\n' > README.md && git add . && git -c user.name=a -c user.email=a@b commit -qm one")
	calls := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), reasons...) }
	sent := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), verdicts...) }

	for line, want := range map[string]string{
		"ls": "README.md", "rg x": "x marks", "git log -3": "one", "cat README.md | head": "shop",
		"source /s 2>/dev/null || true && eval 'ls -a' < /dev/null && pwd -P >| /share/tmp/t-cwd": ".git",
		`cat missing; echo "exit=$?"`: "exit=1\n", `box port web 3000; echo "exit=$?"`: "web:3000\nexit=0\n",
	} {
		out, errOut, code := deskShell(desk, line)
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%q exited %d with %q, want %q: %s", line, code, out, want, errOut)
		}
	}
	readsAfterCdFromOutside(t, desk)
	if got := strings.TrimSpace(deskRead(t, desk, "/share/tmp/t-cwd")); got != "/workspace" {
		t.Errorf("the folder file holds %q", got)
	}
	log := deskRead(t, desk, "/desk/log/wrapper.log")
	if n := len(calls()); n != 0 || strings.Count(log, "END desk-read rc=0") != 7 || strings.Count(log, "END desk rc=0") != 1 || strings.Contains(log, " END rc=") {
		t.Fatalf("reads made %d portal calls, wrapper log:\n%s", n, log)
	}
	confinedTouchCannotWrite(t, desk)

	publishStaysOnTheDesk(t, desk, calls, sent)
	proposeAndAskStayOnTheDesk(t, desk, calls)

	_, _, code := deskShell(desk, "npm test")
	if got := calls()[2:]; code == 0 || len(got) != 1 || got[0] != "/internal/tasks/7/box npm test" {
		t.Errorf("npm test exited %d and asked %q, want one start for npm test", code, got)
	}
}

// deskAndBox starts a desk and a stand-in Box, the Box image running only its ssh server, and gives the desk's
// target for the Box once its ssh answers.
func deskAndBox(t *testing.T, portal string) (desk, box, target string) {
	t.Helper()
	name := "deskprop-" + randHex(t, 4)
	desk, box = name+"-desk", name+"-box"
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", desk, box) })
	mustRun(t, "docker", "run", "-d", "--name", desk, "-e", "MOOR_PORTAL="+portal, "-e", "MOOR_TASK=7",
		"-e", "MOOR_TASK_TOKEN=task-token", image("desk"))
	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "mkdir -p /desk/log && ssh-keygen -q -t ed25519 -N '' -f /keys/id")
	sshd := `mkdir -p ~/.ssh && ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/hostkey && echo "$KEY" > ~/.ssh/authorized_keys && printf 'Port 2222\nHostKey %s/.ssh/hostkey\nPidFile none\nUsePAM no\nStrictModes no\nAuthorizedKeysFile %s/.ssh/authorized_keys\n' ~ ~ > ~/.ssh/c && exec /usr/sbin/sshd -D -e -f ~/.ssh/c`
	mustRun(t, "docker", "run", "-d", "--name", box, "--entrypoint", "sh", "-e", "KEY="+deskRead(t, desk, "/keys/id.pub"), image("box"), "-c", sshd)
	target = "rootless@" + strings.TrimSpace(mustRun(t, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", box))
	eventually(t, time.Minute, "the stand-in Box's ssh", func() bool {
		_, err := runCmd("docker", "exec", desk, "/usr/local/bin/box-ssh", target, "true")
		return err == nil
	})
	return desk, box, target
}

// A folder the agent made with shell commands is in the Box, not on the desk: propose copies it from there.
func TestProposeTakesAFolderThatIsOnlyInTheBox(t *testing.T) {
	dockerTest(t)
	portal, got := proposalPortal(t)
	desk, box, target := deskAndBox(t, portal)
	mustRun(t, "docker", "exec", box, "sh", "-c", "mkdir -p /tmp/prop/skills/x && echo fact > /tmp/prop/skills/x/SKILL.md")
	propose := func(dir string) (string, error) {
		return runCmd("docker", "exec", "-e", "BOX_SSH="+target, desk, "bash", "-c", `propose "Add a fact" `+dir)
	}
	if out, err := propose("/tmp/prop"); err != nil || !strings.Contains(out, "Proposed https://github.com/example-org/team-home/pull/3") {
		t.Fatalf("propose of a folder in the Box: %v: %s", err, out)
	}
	if sent := got(); len(sent) != 1 || len(sent[0].Files) != 1 || sent[0].Files[0].Path != "skills/x/SKILL.md" || sent[0].Files[0].Text != "fact\n" {
		t.Fatalf("sent %+v, want the Box's one file", sent)
	}
	if out, err := propose("/tmp/nowhere"); err == nil || !strings.Contains(out, "no folder /tmp/nowhere on the desk or in the Box") {
		t.Errorf("propose of a folder in neither place: %v: %s", err, out)
	}
}

// A spec file the agent wrote with shell commands is in the Box: propose --repo-spec reads it from there, a relative
// path from the agent's folder.
func TestProposeTakesARepoSpecThatIsOnlyInTheBox(t *testing.T) {
	dockerTest(t)
	portal, got := specPortal(t)
	desk, box, target := deskAndBox(t, portal)
	spec := "hosts:\n  - example.org\n"
	mustRun(t, "docker", "exec", box, "sh", "-c", "mkdir -p /tmp/w && printf '"+spec+"' > /tmp/w/spec.yaml")
	propose := func(file string) (string, error) {
		return runCmd("docker", "exec", "-w", "/tmp", "-e", "BOX_SSH="+target, desk, "bash", "-c", `propose --repo-spec "Allow example.org" `+file)
	}
	if out, err := propose("w/spec.yaml"); err != nil || !strings.Contains(out, "Proposed a repository spec change over v3") {
		t.Fatalf("propose --repo-spec of a file in the Box: %v: %s", err, out)
	}
	if sent := got(); len(sent) != 1 || sent[0]["repo_spec"] != "hosts:\n  - example.org\n" {
		t.Fatalf("sent %+v, want the Box's spec", sent)
	}
	if out, err := propose("/tmp/nowhere.yaml"); err == nil || !strings.Contains(out, "no file /tmp/nowhere.yaml on the desk or in the Box") {
		t.Errorf("propose --repo-spec of a file in neither place: %v: %s", err, out)
	}
}

func confinedTouchCannotWrite(t *testing.T, desk string) {
	t.Helper()
	if out, err := runCmd("docker", "exec", desk, "/usr/local/bin/box", "confine", "/usr/bin/touch", "touch", "/workspace/made"); err == nil {
		t.Errorf("a confined touch wrote in /workspace: %s", out)
	}
}

// readsAfterCdFromOutside runs a read from /tmp that first changes to /workspace, as an agent left elsewhere does.
func readsAfterCdFromOutside(t *testing.T, desk string) {
	t.Helper()
	line := "cd /workspace; ls -a; cat README* | head -1"
	out, err := runCmd("docker", "exec", "-w", "/tmp", desk, "bash.real", "-c", `export BOX_SSH=$HARNESS_BOX_SSH; exec bash -c "$0"`, line)
	if err != nil || !strings.Contains(out, "shop") {
		t.Errorf("%q from /tmp: %v: %s", line, err, out)
	}
}

// publishStaysOnTheDesk runs a publish line whose verdict holds an escaped dollar, then one with a command
// substitution: the first posts the verdict intact, the second is refused, and neither asks for the Box.
func publishStaysOnTheDesk(t *testing.T, desk string, calls, sent func() []string) {
	t.Helper()
	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "echo '<p>13 entries</p>' > /tmp/page.html")
	evidence := `publish /tmp/page.html --verdict "ran ls; echo exit=\$? once: listed 13 entries, exit=0"`
	if out, errOut, code := deskShell(desk, evidence); code != 0 || !slices.Equal(calls(), []string{"/internal/tasks/7/results "}) ||
		!slices.Equal(sent(), []string{"ran ls; echo exit=$? once: listed 13 entries, exit=0"}) {
		t.Fatalf("publish exited %d, made calls %q with verdicts %q: %s%s", code, calls(), sent(), out, errOut)
	}
	_, errOut, code := deskShell(desk, "publish /tmp/page.html --verdict \"$(hostname)\"")
	if want := "publish must run as a single plain command with literal arguments, but this line has a command substitution."; code != 2 || !strings.Contains(errOut, want) || len(calls()) != 1 {
		t.Errorf("a publish line with a command substitution exited %d and made calls %q: %s", code, calls(), errOut)
	}
}

// proposeAndAskStayOnTheDesk runs propose on a folder of the desk, which posts to the portal itself, then ask, which
// fails on the desk with its own message: neither asks for the Box.
func proposeAndAskStayOnTheDesk(t *testing.T, desk string, calls func() []string) {
	t.Helper()
	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "mkdir -p /tmp/prop/skills/x && echo fact > /tmp/prop/skills/x/SKILL.md")
	before := len(calls())
	out, errOut, code := deskShell(desk, `propose "Add a fact" /tmp/prop`)
	if got := calls()[before:]; code != 0 || !slices.Equal(got, []string{"/internal/tasks/7/asks "}) {
		t.Errorf("propose exited %d and made calls %q: %s%s", code, got, out, errOut)
	}
	before = len(calls())
	_, errOut, code = deskShell(desk, `propose "Add a fact" /tmp/nowhere`)
	if got := calls()[before:]; code != 1 || !strings.Contains(errOut, "no folder /tmp/nowhere on the desk, and the task has no Box running") || len(got) != 0 {
		t.Errorf("propose of a missing folder exited %d and made calls %q: %s", code, got, errOut)
	}
	_, errOut, code = deskShell(desk, `ask "Which one?" a b`)
	if got := calls()[before:]; code != 1 || !strings.Contains(errOut, "cannot wait for an answer here") || len(got) != 0 {
		t.Errorf("ask exited %d and made calls %q: %s", code, got, errOut)
	}
}
