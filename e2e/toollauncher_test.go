package e2e

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBoxSSH stands in for the desk's ssh to its Box. It runs the command the wrapper sends in a session of its own,
// as sshd does, with bash on its PATH being fakeBoxBash, so the line reaches the Box's bash as its arguments.
const fakeBoxSSH = "#!/bin/bash.real\n" +
	"mkdir -p /workspace\n" +
	"PATH=/tmp/fakebox:$PATH setsid -w bash.real -c \"$2\" | cat\n" +
	"exit ${PIPESTATUS[0]}\n"

// fakeBoxBash is the Box's bash. It keeps its arguments, one file a call. With /tmp/box-runs it runs them as the Box
// would; else it never runs the line and answers as a Box would, so the desk's files show whether anything ran there.
const fakeBoxBash = "#!/bin/bash.real\n" +
	"mkdir -p /tmp/box-calls\n" +
	"printf '%s\\0' \"$@\" > /tmp/box-calls/$(printf %03d \"$(ls /tmp/box-calls | wc -l)\")\n" +
	"[ ! -e /tmp/box-runs ] || exec bash.real \"$@\"\n" +
	"[ \"$2\" != true ] || exit 0\n" +
	"if [ -e /tmp/box-fails ]; then echo 'bash: line 1: openwiki: command not found' >&2; exit 127; fi\n" +
	"read -r req\n" +
	"echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"serverInfo\":{\"name\":\"fake\",\"version\":\"1\"}}}'\n"

// eofServer answers initialize, then ignores the end of its input and stays up, as a careless server does.
const eofServer = "#!/bin/bash.real\n" +
	"read -r req\n" +
	"echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}'\n" +
	"exec sleep 777\n"

// launchScript runs the claude launcher on the desk with a stub claude, a port 2222 that answers as a started Box's,
// and a portal that keeps the body of a tool note and answers NOTE_CODE. It prints the config the launcher wrote, each
// call to the Box's bash, the note, the launcher's stderr and the output of the written entry run with ENTRY, each in
// base64, how many probe servers are left running, and whether /tmp/pwned exists on the desk.
const launchScript = "mkdir -p /desk/log /tmp/stub && printf '#!/bin/sh\\ncp ~/.claude/moor-mcp.json /tmp/mcp.json\\n' > /tmp/stub/claude && chmod +x /tmp/stub/claude\n" +
	"[ -z \"$FAIL\" ] || touch /tmp/box-fails\n" +
	"[ -z \"$RUNS\" ] || touch /tmp/box-runs\n" +
	"node -e \"require('net').createServer(s => s.end()).listen(2222)\" &\n" +
	"node -e \"require('http').createServer((q, r) => { let b = ''; q.on('data', d => b += d); q.on('end', () => { require('fs').writeFileSync('/tmp/note', q.url + ' ' + q.headers.authorization + ' ' + b); r.statusCode = +(process.env.NOTE_CODE || 204); r.end() }) }).listen(8099)\" &\n" +
	"sleep 1; echo notes > /tmp/i.md\n" +
	"PATH=/tmp/stub:$PATH MOOR_INSTRUCTIONS=/tmp/i.md TASK_PROMPT=p MOOR_TASK_TOKEN=tok MOOR_MCP_URL=http://portal/mcp MOOR_PORTAL=http://127.0.0.1:8099 MOOR_TASK=7 BOX_SSH=node@127.0.0.1 /usr/local/lib/harness/claude 2>/tmp/launch-err\n" +
	"if [ -n \"$ENTRY\" ]; then echo desk-side > /tmp/desk-marker; mapfile -t cmd < <(jq -r '.mcpServers.wiki | [.command] + .args | .[]' /tmp/mcp.json)\n" +
	"  echo '{}' | BOX_SSH=node@127.0.0.1 \"${cmd[@]}\" > /tmp/entry-out 2>&1; echo \"entry $(base64 -w0 /tmp/entry-out)\"; fi\n" +
	"echo \"mcp $(base64 -w0 /tmp/mcp.json)\"; echo \"note $(base64 -w0 /tmp/note 2>/dev/null)\"; echo \"err $(base64 -w0 /tmp/launch-err)\"\n" +
	"for f in /tmp/box-calls/*; do [ -e \"$f\" ] && echo \"call $(base64 -w0 \"$f\")\"; done\n" +
	"echo \"left $(for p in /proc/[0-9]*; do tr '\\0' ' ' < $p/cmdline 2>/dev/null; echo; done | grep -c '^sleep 777')\"\n" +
	"[ -e /tmp/pwned ] && echo pwned || echo clean\n"

type launched struct {
	config                map[string]map[string]json.RawMessage
	raw, note, err, entry string
	// calls are the argument lists of each call to the Box's bash, in order.
	calls [][]string
	left  string
	pwned bool
}

func launchClaude(t *testing.T, env ...string) launched {
	t.Helper()
	dir := t.TempDir()
	args := []string{"run", "--rm", "--entrypoint", "bash.real"}
	for name, body := range map[string]string{"box-ssh": fakeBoxSSH, "bash": fakeBoxBash, "eof-server": eofServer} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755))
	}
	args = append(args, "-v", filepath.Join(dir, "box-ssh")+":/usr/local/bin/box-ssh:ro", "-v", filepath.Join(dir, "bash")+":/tmp/fakebox/bash:ro", "-v", filepath.Join(dir, "eof-server")+":/tmp/eof-server:ro")
	for _, e := range env {
		args = append(args, "-e", e)
	}
	out, err := runCmd("docker", append(args, image("desk"), "-c", launchScript)...)
	if err != nil {
		t.Fatalf("the launcher: %v: %s", err, out)
	}
	return readLaunch(t, out)
}

func readLaunch(t *testing.T, out string) launched {
	t.Helper()
	var l launched
	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(line, " ")
		b, _ := base64.StdEncoding.DecodeString(val)
		switch key {
		case "mcp":
			l.raw = string(b)
			must(t, json.Unmarshal(b, &l.config))
		case "call":
			l.calls = append(l.calls, strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"))
		case "note":
			l.note = string(b)
		case "err":
			l.err = string(b)
		case "entry":
			l.entry = string(b)
		case "left":
			l.left = val
		case "pwned":
			l.pwned = true
		}
	}
	return l
}

// sentLine says whether some call to the Box's bash carried run as one argument, byte for byte.
func (l launched) sentLine(run string) bool {
	for _, c := range l.calls {
		for _, a := range c[1:] {
			if a == run {
				return true
			}
		}
	}
	return false
}

type stdioEntry struct {
	Type, Command string
	Args          []string
}

// The run line reaches the Box byte for byte and the config holds it byte for byte; the desk never evaluates it.
func TestTheClaudeLauncherLoadsTheDeclaredToolThroughTheBoxAndNeverRunsItsLineOnTheDesk(t *testing.T) {
	dockerTest(t)
	run := "cd '/workspace/site' && echo \"a\" 'b' \\ $(touch /tmp/pwned) `touch /tmp/pwned`; touch /tmp/pwned"
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN="+run)
	if l.pwned {
		t.Fatal("the desk has /tmp/pwned: the run line ran on the desk")
	}
	var wiki stdioEntry
	must(t, json.Unmarshal(l.config["mcpServers"]["wiki"], &wiki))
	want := []string{"MOOR_BOX_ONLY=1", "/usr/bin/bash", "-c", run}
	if wiki.Type != "stdio" || wiki.Command != "/usr/bin/env" || strings.Join(wiki.Args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("the wiki entry is %+v, want /usr/bin/env %q: %s", wiki, want, l.raw)
	}
	if _, ok := l.config["mcpServers"]["moor"]; !ok {
		t.Errorf("moor's own server is gone: %s", l.raw)
	}
	if len(l.calls) != 2 || l.calls[0][1] != "true" || !l.sentLine(run) {
		t.Errorf("the Box's bash got %q, want the start check and the run line as is", l.calls)
	}
}

// Claude Code 2.1.326 sets an entry's env over the variables it passes on. Were MOOR_BOX_ONLY dropped from it, the
// entry still sets it itself, so a line the desk would keep as a read still goes to the Box.
func TestTheWrittenEntryGoesToTheBoxWithoutTheConfigsEnv(t *testing.T) {
	dockerTest(t)
	run := "cd '/workspace' && cat /tmp/desk-marker"
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN="+run, "ENTRY=1")
	if len(l.calls) == 0 {
		t.Fatalf("the Box's bash got nothing; the entry printed %q", l.entry)
	}
	last := l.calls[len(l.calls)-1]
	if strings.Contains(l.entry, "desk-side") || len(last) != 2 || last[1] != run {
		t.Errorf("the entry printed %q and the Box's last call was %q, want the line in the Box alone", l.entry, last)
	}
}

// A server that ignores the end of its input is stopped in the Box when the probe ends: no process is left behind.
func TestTheProbeLeavesNoServerRunningInTheBox(t *testing.T) {
	dockerTest(t)
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN=cd '/workspace' && /tmp/eof-server", "RUNS=1")
	if l.left != "0" {
		t.Errorf("%s probe servers are left running in the Box, want none", l.left)
	}
	if _, ok := l.config["mcpServers"]["wiki"]; !ok {
		t.Errorf("the server answered initialize, yet the config does not load it: %s", l.raw)
	}
}

func TestAToolThatDoesNotStartLeavesANoteAndTheAgentStartsWithMoorsTools(t *testing.T) {
	dockerTest(t)
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN=cd '/workspace' && openwiki mcp --host claude", "FAIL=1")
	if _, ok := l.config["mcpServers"]["wiki"]; ok {
		t.Errorf("the config loads a tool that did not start: %s", l.raw)
	}
	if _, ok := l.config["mcpServers"]["moor"]; !ok {
		t.Errorf("moor's own server is gone: %s", l.raw)
	}
	want := `/internal/tasks/7/tool-not-started Bearer tok {"name":"wiki","error":"bash: line 1: openwiki: command not found"}`
	if strings.Join(strings.Fields(l.note), "") != strings.Join(strings.Fields(want), "") {
		t.Errorf("the portal was told %q, want %q", l.note, want)
	}
	if l.err != "" {
		t.Errorf("the launcher wrote %q to its log, want nothing for a note the portal took", l.err)
	}
}

// A note the portal refuses is not lost in silence: the launcher says so on its log, and the agent still starts.
func TestANoteThePortalRefusesIsWrittenToTheLaunchersLog(t *testing.T) {
	dockerTest(t)
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN=cd '/workspace' && openwiki mcp --host claude", "FAIL=1", "NOTE_CODE=401")
	if !strings.HasPrefix(l.err, "harness: the portal answered 401 to the note that tool wiki did not start") || strings.Count(l.err, "\n") != 1 {
		t.Errorf("the launcher's log is %q, want one line naming the refused note", l.err)
	}
	if _, ok := l.config["mcpServers"]["moor"]; !ok {
		t.Errorf("the agent did not start with moor's own server: %s", l.raw)
	}
}

// A run line shaped as one the desk keeps, a reader or Cursor's state marker, still goes only to the Box.
func TestADeclaredToolLineTheDeskWouldKeepStillGoesToTheBox(t *testing.T) {
	dockerTest(t)
	for _, run := range []string{"cd '/workspace' && cat /etc/hostname", "cd '/workspace' && touch /tmp/pwned __CURSOR_STATE_MARKER__", "publish /tmp/x done"} {
		l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN="+run)
		if l.pwned || len(l.calls) != 2 || !l.sentLine(run) {
			t.Errorf("%q: the Box's bash got %q and the desk has /tmp/pwned: %v, want the line in the Box alone", run, l.calls, l.pwned)
		}
	}
}

// A repository with no tool gets the config develop wrote, and the desk sends nothing to the Box at start.
func TestTheClaudeLauncherWithNoToolWritesMoorsServerAloneAndStartsNoBox(t *testing.T) {
	dockerTest(t)
	l := launchClaude(t)
	want := `{"mcpServers": {"moor": {"type": "http", "url": "http://portal/mcp", "headers": {"Authorization": "Bearer tok"}}}}` + "\n"
	if l.raw != want {
		t.Errorf("the config is %q, want %q", l.raw, want)
	}
	if len(l.calls) != 0 {
		t.Errorf("the Box's bash got %q at start, want nothing", l.calls)
	}
}
