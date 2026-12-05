package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// TestOnlyTheAgentShellGetsTheCredential sends one request to the credentialed fake api.github.com from the Box
// shell, one from a nested container and one from a build step. The proxy decrypts all three, and adds the credential
// to the shell's alone.
func TestOnlyTheAgentShellGetsTheCredential(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fake := &fakeGraph{}
	caPEM, apiAddr := fakeAPIOverTLS(t, fake, "other-api.test")
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moordc-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	proxyImage := trustingProxy(t, dir, prefix, caPEM)
	src := startSource(t, dir, gitKey)
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(ghDoc, "")}, nil)
	mid := joined(t, pt, runnerBin, dir+"/runner.key")
	args := withProxyImage(src.runnerArgs(), proxyImage)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", dir + "/runner.key", "-prefix", prefix}, args...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	svc := task.New(db, clock{}, standinTasks)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "/review the repository\n\033[201~ and say \"hi\"", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	fwd := apiAlias(t, dir, prefix, id, apiAddr, "other-api.test")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	promptTyped(t, prefix+"-"+string(id)+"-desk", promptLine, "/review the repository\n\033[201~ and say \"hi\"")
	credentialOnlyFromTheShell(t, prefix+"-"+string(id)+"-box", fake)
	mustRun(t, "docker", "rm", "-f", fwd)
	cancelled(t, svc, id, prefix)
}

func credentialOnlyFromTheShell(t *testing.T, box string, fake *fakeGraph) {
	const curl = "curlimages/curl:8.17.0@sha256:935d9100e9ba842cdb060de42472c7ca90cfe9a7c96e4dacb55e79e560b3ff40"
	const repo = "https://api.github.com/repos/example-org/shop-web"
	for _, c := range []struct{ who, line, auth string }{
		{"the agent shell", "cd /workspace/shop-web && gh api repos/example-org/shop-web --jq .full_name", "token " + ghKey},
		{"a nested container", "docker run --rm " + curl + " -sSf " + repo, ""},
		{"a build step", "mkdir -p /tmp/credbuild && printf 'FROM " + curl + "\\nRUN curl -sSf " + repo + "\\n' > /tmp/credbuild/Dockerfile && " +
			"docker build -q --no-cache -t moor-cred-build /tmp/credbuild && docker rmi moor-cred-build", ""},
	} {
		before := len(fake.recorded())
		out := inBox(t, box, c.line+" 2>&1; echo rc=$?")
		calls := fake.recorded()[before:]
		if !strings.HasSuffix(out, "rc=0") || len(calls) != 1 || calls[0].Path != "/repos/example-org/shop-web" {
			t.Errorf("%s: %d calls reached the fake, want 1 to the repository:\n%s", c.who, len(calls), out)
			continue
		}
		if calls[0].Auth != c.auth {
			t.Errorf("%s reached the fake with an Authorization of %d bytes, want %d", c.who, len(calls[0].Auth), len(c.auth))
		}
	}
}
