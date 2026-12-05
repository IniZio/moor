package e2e

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// moorFake answers initialize after argv[2] ms and, as the runner, types the prompt in argv[3], when there is one, once
// the first launch answered tools/list, and the restart line in argv[4] once each later launch did.
const moorFake = `const http = require('http'), fs = require('fs'), {execFile} = require('child_process');
const delay = Number(process.argv[2]), prompt = fs.readFileSync(process.argv[3], 'utf8'), restart = fs.readFileSync(process.argv[4], 'utf8');
const launches = new Set();
http.createServer((q, s) => {
  let b = '';
  q.on('data', d => b += d);
  q.on('end', () => {
    if (q.method !== 'POST' || !q.url.split('?')[0].endsWith('/mcp')) { s.writeHead(204); return s.end(); }
    const m = JSON.parse(b);
    if (m.id === undefined) { s.writeHead(202); return s.end(); }
    const result = m.method === 'initialize'
      ? {protocolVersion: m.params.protocolVersion, capabilities: {tools: {}}, serverInfo: {name: 'moor', version: '1'}}
      : m.method === 'tools/list' ? {tools: [{name: 'ask', description: 'Ask a person.', inputSchema: {type: 'object'}}]} : {};
    setTimeout(() => {
      s.writeHead(200, {'Content-Type': 'application/json'});
      s.end(JSON.stringify({jsonrpc: '2.0', id: m.id, result}));
      const launch = new URL(q.url, 'http://moor').searchParams.get('launch');
      if (m.method === 'tools/list' && prompt && !launches.has(launch)) {
        execFile('hc', ['send', 'agent', launches.size ? restart : prompt]);
        launches.add(launch);
      }
    }, m.method === 'initialize' ? delay : 0);
  });
}).listen(8897, '127.0.0.1');`

// typedLaunch runs a launcher under herdr-core as the runner does, as launch L1, then waits until wait holds.
func typedLaunch(launcher, env, prompt string, delayMs int, wait string) string {
	return "cat > /tmp/moor.js <<'JS'\n" + moorFake + "\nJS\n" +
		"echo " + base64.StdEncoding.EncodeToString([]byte(prompt)) + " | base64 -d > /tmp/prompt\n" +
		"echo " + base64.StdEncoding.EncodeToString([]byte(restartLine)) + " | base64 -d > /tmp/restart\n" +
		"node /tmp/moor.js " + strconv.Itoa(delayMs) + " /tmp/prompt /tmp/restart &\nhc server start >/dev/null 2>&1\n" + relaunch(launcher, env, "L1", wait)
}

// relaunch runs the launcher in the session agent again as launch, then waits until wait holds.
func relaunch(launcher, env, launch, wait string) string {
	return "hc run --bg --no-parent --name agent bash.real -c " + shellQuote("export MOOR_PORTAL=http://127.0.0.1:8897 MOOR_TASK=1 MOOR_TASK_TOKEN=t MOOR_MCP_URL='http://127.0.0.1:8897/internal/tasks/1/mcp?launch="+launch+"' "+env+"; exec "+launcher) + " >/dev/null\n" +
		"for i in $(seq 120); do " + wait + " && break; sleep 0.5; done\n"
}

const (
	// restartLine is the runner's line to a later launch, which the relaunch test hears it type.
	restartLine = "[desk] The session restarted. The task's prompt is in " + promptFile + ". If you were waiting on an ask, its answer still arrives as a message, so end your turn to wait; otherwise carry on with the task."
	promptFile  = "/share/prompt.md"
	promptLine  = "Your task is in " + promptFile + ". Read it and do what it says."
)

// shapedPrompt has lines, indents, quotes, backticks, $, non-ASCII and command prefixes past line one, over 16 KiB.
func shapedPrompt() string {
	var b strings.Builder
	b.WriteString("Fix the checkout.\n")
	for i := 0; b.Len() < 17<<10; i++ {
		fmt.Fprintf(&b, "    line %d: \"double\" 'single' `tick` $HOME ${PATH} ünïcødé 你好 🚀 \\ back\n", i)
	}
	b.WriteString("/not a command !nor this #nor this")
	return b.String()
}

// promptTyped waits for the stand-in in desk to hear a paste, which must be heard, and checks PromptFile holds file.
func promptTyped(t *testing.T, desk, heard, file string) {
	t.Helper()
	var got string
	eventually(t, time.Minute, "the stand-in heard the prompt", func() bool {
		var err error
		got, err = runCmd("docker", "exec", desk, "cat", "/desk/prompt.heard")
		return err == nil
	})
	if got != heard {
		t.Errorf("the stand-in heard %d bytes, want %d: %.300q", len(got), len(heard), got)
	}
	if on, err := runCmd("docker", "exec", desk, "cat", promptFile); err != nil || on != file {
		t.Errorf("%s holds %.300q (%v), want %.300q", promptFile, on, err, file)
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// A portal slow to connect: the model's first request still names the moor tools and carries the typed prompt.
func TestClaudesFirstRequestHasTheMoorToolsOfASlowToConnectPortal(t *testing.T) {
	dockerTest(t)
	prompt := "First list your Boxes with the moor tools.\nThen say \"done\"."
	script := "cat > /tmp/recorder.js <<'JS'\n" + bodyRecorder + "\nJS\nnode /tmp/recorder.js &\n" +
		typedLaunch("/usr/local/lib/harness/claude", "MOOR_INSTRUCTIONS=/dev/null", prompt, 2000, "grep -qs 'POST /v1/messages' /tmp/bodies.log") +
		"cat /tmp/bodies.log"
	out, err := runCmd("docker", "run", "--rm", "--entrypoint", "/usr/bin/bash.real",
		"-e", "ANTHROPIC_API_KEY=sk-ant-synthetic-0123456789abcdef", "-e", "ANTHROPIC_BASE_URL=http://127.0.0.1:8898",
		"-e", "GIT_SSH_COMMAND=false", image("desk"), "-c", script)
	_, first, _ := strings.Cut(out, "POST /v1/messages")
	if err != nil || first == "" {
		t.Fatalf("the CLI never asked the model (%v), so the run proves nothing: %q", err, out)
	}
	first, _, _ = strings.Cut(first, "\nPOST ")
	if !strings.Contains(first, "mcp__moor__ask") {
		t.Errorf("the model's first request lacks the moor tools: %.2000s", first)
	}
	if quoted, _ := json.Marshal(prompt); !strings.Contains(first, string(quoted[1:len(quoted)-1])) {
		t.Errorf("the model's first request lacks the prompt as one message: %.3000s", first)
	}
	if n := strings.Count(first, "First list your Boxes"); n != 1 {
		t.Errorf("the first request holds the prompt %d times, want once", n)
	}
}

// modelStandIn records each request in /tmp/bodies.log and answers every message with one line of text.
const modelStandIn = `const http = require('http'), fs = require('fs');
http.createServer((q, s) => {
  let b = '';
  q.on('data', d => b += d);
  q.on('end', () => {
    fs.appendFileSync('/tmp/bodies.log', q.method + ' ' + q.url + '\n' + b + '\n');
    if (!/^\/v1\/messages(\?|$)/.test(q.url)) { s.writeHead(404); return s.end('{}'); }
    const m = JSON.parse(b), text = 'Marker reply-4c1e.';
    const msg = {id: 'msg_1', type: 'message', role: 'assistant', model: m.model, content: [], stop_reason: null, stop_sequence: null, usage: {input_tokens: 1, output_tokens: 1}};
    if (!m.stream) { s.writeHead(200, {'Content-Type': 'application/json'}); return s.end(JSON.stringify({...msg, content: [{type: 'text', text}], stop_reason: 'end_turn'})); }
    s.writeHead(200, {'Content-Type': 'text/event-stream'});
    const ev = (type, data) => s.write('event: ' + type + '\ndata: ' + JSON.stringify({type, ...data}) + '\n\n');
    ev('message_start', {message: msg});
    ev('content_block_start', {index: 0, content_block: {type: 'text', text: ''}});
    ev('content_block_delta', {index: 0, delta: {type: 'text_delta', text}});
    ev('content_block_stop', {index: 0});
    ev('message_delta', {delta: {stop_reason: 'end_turn', stop_sequence: null}, usage: {output_tokens: 3}});
    ev('message_stop', {});
    s.end();
  });
}).listen(8898, '127.0.0.1');`

// A relaunch mid-task: claude takes up its conversation and gets the restart line, and the prompt is not typed again.
func TestARelaunchedClaudeResumesItsConversationAndGetsTheRestartLine(t *testing.T) {
	dockerTest(t)
	prompt := "First list your Boxes with the moor tools.\nThen say \"done\"."
	launcher, env := "/usr/local/lib/harness/claude", "MOOR_INSTRUCTIONS=/dev/null"
	script := "mkdir -p /desk /workspace && cd /workspace\ncat > /tmp/model.js <<'JS'\n" + modelStandIn + "\nJS\nnode /tmp/model.js &\n" +
		typedLaunch(launcher, env, prompt, 0, "grep -qs 'Marker reply-4c1e' ~/.claude/projects/*/*.jsonl") +
		"pkill -KILL -f '^claude '\nfor i in $(seq 60); do pgrep -f harness/claude >/dev/null || break; sleep 0.5; done\n" +
		"echo RELAUNCH >> /tmp/bodies.log\n" + relaunch(launcher, env, "L2", "grep -qs 'The session restarted' /tmp/bodies.log") + "sleep 1\ncat /tmp/bodies.log"
	out, err := runCmd("docker", "run", "--rm", "--entrypoint", "/usr/bin/bash.real",
		"-e", "ANTHROPIC_API_KEY=sk-ant-synthetic-0123456789abcdef", "-e", "ANTHROPIC_BASE_URL=http://127.0.0.1:8898",
		"-e", "GIT_SSH_COMMAND=false", image("desk"), "-c", script)
	first, after, _ := strings.Cut(out, "RELAUNCH")
	if err != nil || !strings.Contains(first, "POST /v1/messages") {
		t.Fatalf("the first launch never asked the model (%v), so the run proves nothing: %.3000q", err, out)
	}
	var resumed string
	for _, req := range strings.Split(after, "\nPOST ") {
		if strings.Contains(req, "The session restarted") {
			resumed = req
		}
	}
	if resumed == "" {
		t.Fatalf("the relaunch never asked the model with the restart line: %.3000q", after)
	}
	if !strings.Contains(resumed, "Marker reply-4c1e") {
		t.Errorf("the relaunch's request lacks the earlier answer, so it did not resume: %.3000s", resumed)
	}
	if n := strings.Count(resumed, "First list your Boxes"); n != 1 {
		t.Errorf("the relaunch's request holds the prompt %d times, want once: %.3000s", n, resumed)
	}
}
