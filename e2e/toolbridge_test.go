package e2e

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeToolSetup installs a stdio server in the Box that answers initialize with the host it runs on as its name.
const fakeToolSetup = "printf '%s\\n' '#!/bin/sh' 'read -r req' " +
	"'printf \"{\\\"jsonrpc\\\":\\\"2.0\\\",\\\"id\\\":1,\\\"result\\\":{\\\"protocolVersion\\\":\\\"2025-06-18\\\",\\\"capabilities\\\":{},\\\"serverInfo\\\":{\\\"name\\\":\\\"%s\\\",\\\"version\\\":\\\"1\\\"}}}\\\\n\" \"$(hostname)\"' " +
	"> /tmp/fake-mcp && chmod +x /tmp/fake-mcp"

// The bridge the claude launcher writes, the desk's bash with MOOR_BOX_ONLY, starts the Box on its first call and runs
// the declared server there: it answers initialize over the desk's stdin and stdout, named for the Box's host.
func TestTheDeclaredToolBridgeRunsTheServerInTheBoxAndAnswersInitialize(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: fakeToolSetup})
	desk := l.name("desk")
	ctx, cancel := bounded(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", desk, "bash.real", "-c",
		"export BOX_SSH=$HARNESS_BOX_SSH MOOR_BOX_ONLY=1; exec /usr/bin/bash -c \"$0\"", "cd '/workspace/shop-web' && /tmp/fake-mcp")
	cmd.Stdin = strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}\n")
	began := time.Now()
	out, err := cmd.Output()
	took := time.Since(began)
	if err != nil {
		t.Fatalf("the bridge: %v: %s", err, out)
	}
	var answer struct {
		ID     int
		Result struct{ ServerInfo struct{ Name string } }
	}
	if err := json.Unmarshal(out, &answer); err != nil || answer.ID != 1 {
		t.Fatalf("the bridge answered %q (%v), want the server's answer to initialize", out, err)
	}
	deskHost := strings.TrimSpace(mustRun(t, "docker", "exec", desk, "hostname"))
	boxHost := strings.TrimSpace(mustRun(t, "docker", "exec", l.name("box"), "hostname"))
	t.Logf("a cold Box start and initialize took %s; the server named %q, the Box is %q, the desk %q", took.Round(100*time.Millisecond), answer.Result.ServerInfo.Name, boxHost, deskHost)
	if got := answer.Result.ServerInfo.Name; got != boxHost || got == deskHost {
		t.Errorf("the server ran on %q, want the Box %q, not the desk %q", got, boxHost, deskHost)
	}
	if _, err := runCmd("docker", "exec", desk, "test", "-e", "/tmp/fake-mcp"); err == nil {
		t.Error("the desk has the server's program, which only the Box's setup made")
	}
	l.cancel(t)
}
