package e2e

import (
	"strings"
	"testing"
)

const bodyRecorder = `const http = require('http'), fs = require('fs');
http.createServer((q, s) => {
  let b = '';
  q.on('data', d => b += d);
  q.on('end', () => { fs.appendFileSync('/tmp/bodies.log', q.method + ' ' + q.url + '\n' + b + '\n'); s.writeHead(401); s.end('{}'); });
}).listen(8898, '127.0.0.1');`

// workspace makes /workspace a repository whose AGENTS.md and CLAUDE.md each hold a marker, committed so git status shows any file the launcher writes.
const workspace = "cd /workspace && git init -q && echo 'Marker repo-agents-7f3a: run make check.' > AGENTS.md && " +
	"echo 'Marker repo-claude-91bc: name the ticket.' > CLAUDE.md && git add -A && " +
	"git -c user.name=t -c user.email=t@t commit -qm init\n"

func TestClaudeReadsTheContractThenTheRepositorysAgentsAndClaudeFiles(t *testing.T) {
	dockerTest(t)
	script := workspace + "cat > /tmp/recorder.js <<'JS'\n" + bodyRecorder + "\nJS\n" +
		"node /tmp/recorder.js &\nsleep 1\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		"MOOR_INSTRUCTIONS=/tmp/contract.md TASK_PROMPT=hello timeout 30 script -qec /usr/local/lib/harness/claude /dev/null </dev/null >/dev/null 2>&1\n" +
		"echo status: $(git status --porcelain | wc -l)\ncat /tmp/bodies.log"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real",
		"-e", "ANTHROPIC_API_KEY=sk-ant-synthetic-0123456789abcdef", "-e", "ANTHROPIC_BASE_URL=http://127.0.0.1:8898",
		"-e", "GIT_SSH_COMMAND=false", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	if !strings.Contains(out, "status: 0\n") {
		t.Errorf("the launcher left files in /workspace: %s", out)
	}
	_, bodies, _ := strings.Cut(out, "POST /v1/messages")
	if bodies == "" {
		t.Fatalf("the CLI never asked the model, so the run proves nothing: %q", out)
	}
	contract := strings.Index(bodies, "Follow the repository's written rules and its history")
	agents := strings.Index(bodies, "Marker repo-agents-7f3a")
	claude := strings.Index(bodies, "Marker repo-claude-91bc")
	if contract < 0 || agents < contract || claude < agents {
		t.Errorf("the model's first request holds the contract at %d, AGENTS.md at %d, CLAUDE.md at %d; want all three in that order", contract, agents, claude)
	}
}

func TestGrokFindsTheContractAsItsGlobalAgentsFileBesideTheRepositorysOwn(t *testing.T) {
	dockerTest(t)
	script := workspace + "mkdir -p /tmp/shim && cat > /tmp/shim/grok <<'SH'\n#!/bin/bash.real\necho \"$*\" > /tmp/grok.args\nSH\nchmod +x /tmp/shim/grok\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		"MOOR_INSTRUCTIONS=/tmp/contract.md TASK_PROMPT=hello PATH=/tmp/shim:$PATH /usr/local/lib/harness/grok\n" +
		"echo args: $(cat /tmp/grok.args)\necho status: $(git status --porcelain | wc -l)\n" +
		"cmp /tmp/contract.md ~/.grok/AGENTS.md && echo same\ngrok inspect"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	args, _, _ := strings.Cut(out[strings.Index(out, "args: "):], "\n")
	if strings.Contains(args, "--rules") || !strings.HasSuffix(args, " hello") {
		t.Errorf("grok ran with %q; want the task prompt and no --rules", args)
	}
	for _, want := range []string{"status: 0\n", "same\n", ".grok/AGENTS.md", "/workspace/AGENTS.md", "/workspace/CLAUDE.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("the run lacks %q: %s", want, out)
		}
	}
}
