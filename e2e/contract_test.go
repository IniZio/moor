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

// teamNotes places the organisation's notes on the repository where fetch-skills puts them.
const teamNotes = "mkdir -p /desk/notes && echo 'Marker team-notes-5d2e: subjects read [WP-n].' > /desk/notes/AGENTS.md\n"

func TestClaudeReadsTheContractThenTheTeamNotesThenTheRepositorysAgentsAndClaudeFiles(t *testing.T) {
	dockerTest(t)
	script := workspace + teamNotes + "cat > /tmp/recorder.js <<'JS'\n" + bodyRecorder + "\nJS\n" +
		"node /tmp/recorder.js &\ncp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		typedLaunch("/usr/local/lib/harness/claude", "MOOR_INSTRUCTIONS=/tmp/contract.md", "hello", 0, "grep -qs 'POST /v1/messages' /tmp/bodies.log") +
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
	notes := strings.Index(bodies, "Marker team-notes-5d2e")
	agents := strings.Index(bodies, "Marker repo-agents-7f3a")
	claude := strings.Index(bodies, "Marker repo-claude-91bc")
	if contract < 0 || notes < contract || agents < notes || claude < agents {
		t.Errorf("the model's first request holds the contract at %d, the organisation notes at %d, AGENTS.md at %d, CLAUDE.md at %d; want all four in that order", contract, notes, agents, claude)
	}
}

func TestGrokFindsTheContractAndTheTeamNotesAsGlobalFilesBeforeTheRepositorysOwn(t *testing.T) {
	dockerTest(t)
	script := workspace + teamNotes + "mkdir -p /tmp/shim && cat > /tmp/shim/grok <<'SH'\n#!/bin/bash.real\necho \"$*\" > /tmp/grok.args\nSH\nchmod +x /tmp/shim/grok\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		"MOOR_INSTRUCTIONS=/tmp/contract.md PATH=/tmp/shim:$PATH /usr/local/lib/harness/grok\n" +
		"echo args: $(cat /tmp/grok.args)\necho status: $(git status --porcelain | wc -l)\n" +
		"cmp /tmp/contract.md ~/.grok/AGENTS.md && echo same\ncmp /desk/notes/AGENTS.md ~/.grok/rules/team-notes.md && echo notes\ngrok inspect"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	args, _, _ := strings.Cut(out[strings.Index(out, "args: "):], "\n")
	if strings.Contains(args, "--rules") || strings.Contains(args, "hello") {
		t.Errorf("grok ran with %q; want no prompt, which moor types once grok lists the moor tools, and no --rules", args)
	}
	for _, want := range []string{"status: 0\n", "same\n", "notes\n", ".grok/AGENTS.md", "/workspace/AGENTS.md", "/workspace/CLAUDE.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("the run lacks %q: %s", want, out)
		}
	}
	contract, notes, agents := strings.Index(out, ".grok/AGENTS.md ("), strings.Index(out, ".grok/rules/team-notes.md ("), strings.Index(out, "/workspace/AGENTS.md (")
	if contract < 0 || notes < contract || agents < notes {
		t.Errorf("grok inspect lists the contract at %d, the organisation notes at %d, the repository's AGENTS.md at %d; want that order: %s", contract, notes, agents, out)
	}
}

// A portal one release back starts the new desk image with TASK_PROMPT and types nothing, so each launcher still
// launches with the prompt it is given. Remove this a release after typed prompts.
func TestALauncherGivenTASKPROMPTLaunchesWithItForAPortalOneReleaseBack(t *testing.T) {
	dockerTest(t)
	script := "mkdir -p /tmp/shim && cat > /tmp/shim/claude <<'SH'\n#!/bin/bash.real\nprintf '%s:' \"$(basename \"$0\")\"; printf ' [%s]' \"$@\"; echo\nSH\n" +
		"cp /tmp/shim/claude /tmp/shim/grok && chmod +x /tmp/shim/*\n" +
		"for h in claude grok; do\n  MOOR_INSTRUCTIONS=/dev/null TASK_PROMPT='fix the build' PATH=/tmp/shim:$PATH /usr/local/lib/harness/$h\n" +
		"  rm -f /share/ask/session\n  MOOR_INSTRUCTIONS=/dev/null PATH=/tmp/shim:$PATH /usr/local/lib/harness/$h\ndone"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	runs := strings.Split(strings.TrimSpace(out), "\n")
	if len(runs) != 4 {
		t.Fatalf("want four launches, got: %s", out)
	}
	for i, h := range []string{"claude", "claude", "grok", "grok"} {
		given := i%2 == 0
		if !strings.HasPrefix(runs[i], h+":") || strings.HasSuffix(runs[i], " [fix the build]") != given || strings.Count(runs[i], "fix the build") != map[bool]int{true: 1}[given] {
			t.Errorf("%s given the prompt %v ran as %q; want the prompt as its last argument only when given", h, given, runs[i])
		}
	}
}

func TestALauncherRunsOnTheModelTheTaskNames(t *testing.T) {
	dockerTest(t)
	script := "mkdir -p /tmp/shim && cat > /tmp/shim/claude <<'SH'\n#!/bin/bash.real\nprintf '%s:' \"$(basename \"$0\")\"; printf ' [%s]' \"$@\"; echo\nSH\n" +
		"cp /tmp/shim/claude /tmp/shim/grok && chmod +x /tmp/shim/*\n" +
		"for h in claude grok; do\n  MOOR_MODEL='large-2' MOOR_INSTRUCTIONS=/dev/null PATH=/tmp/shim:$PATH /usr/local/lib/harness/$h\ndone"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	if runs := strings.Split(strings.TrimSpace(out), "\n"); len(runs) != 2 || strings.Count(out, " [--model] [large-2]") != 2 {
		t.Errorf("want each agent launched on the model large-2, got: %s", out)
	}
}

// perRepo lays out two repositories at /workspace/<name> with the import lists the runner writes for them.
const perRepo = "mkdir -p /workspace/.moor-imports /workspace/shop-web /workspace/handbook && " +
	"echo 'Marker web-claude-3c1d.' > /workspace/shop-web/CLAUDE.md && echo 'Marker book-agents-8e2f.' > /workspace/handbook/AGENTS.md && " +
	"echo /workspace/shop-web/CLAUDE.md > /workspace/.moor-imports/shop-web && echo /workspace/handbook/AGENTS.md > /workspace/.moor-imports/handbook\n"

func TestClaudeImportsEachPrefetchedRepositorysFiles(t *testing.T) {
	dockerTest(t)
	script := perRepo + "cat > /tmp/recorder.js <<'JS'\n" + bodyRecorder + "\nJS\n" + "node /tmp/recorder.js &\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		typedLaunch("/usr/local/lib/harness/claude", "MOOR_INSTRUCTIONS=/tmp/contract.md", "hello", 0, "grep -qs 'POST /v1/messages' /tmp/bodies.log") +
		"cat /tmp/bodies.log"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real",
		"-e", "ANTHROPIC_API_KEY=sk-ant-synthetic-0123456789abcdef", "-e", "ANTHROPIC_BASE_URL=http://127.0.0.1:8898", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	_, bodies, _ := strings.Cut(out, "POST /v1/messages")
	if !strings.Contains(bodies, "Marker web-claude-3c1d") || !strings.Contains(bodies, "Marker book-agents-8e2f") {
		t.Errorf("the model's first request lacks a prefetched repository's file: %q", out)
	}
}

func TestGrokLoadsEachPrefetchedRepositorysFilesAsRules(t *testing.T) {
	dockerTest(t)
	script := perRepo + "mkdir -p /tmp/shim && printf '#!/bin/bash.real\\n' > /tmp/shim/grok && chmod +x /tmp/shim/grok\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		"MOOR_INSTRUCTIONS=/tmp/contract.md TASK_PROMPT=hello PATH=/tmp/shim:$PATH /usr/local/lib/harness/grok\ngrok inspect"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	for _, want := range []string{".grok/rules/repo-shop-web-CLAUDE.md", ".grok/rules/repo-handbook-AGENTS.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("grok inspect lacks %q: %s", want, out)
		}
	}
}

func TestGrokOfATaskWithNoTeamNotesHasNoNotesRule(t *testing.T) {
	dockerTest(t)
	script := workspace + "mkdir -p ~/.grok/rules && echo stale > ~/.grok/rules/team-notes.md\n" +
		"mkdir -p /tmp/shim && printf '#!/bin/bash.real\\n' > /tmp/shim/grok && chmod +x /tmp/shim/grok\n" +
		"cp /usr/local/share/harness/AGENTS.md /tmp/contract.md\n" +
		"MOOR_INSTRUCTIONS=/tmp/contract.md TASK_PROMPT=hello PATH=/tmp/shim:$PATH /usr/local/lib/harness/grok\n" +
		"ls -A ~/.grok/rules; echo end"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	if strings.TrimSpace(out) != "end" {
		t.Errorf("~/.grok/rules holds a notes file with no organisation notes on the desk: %s", out)
	}
}
