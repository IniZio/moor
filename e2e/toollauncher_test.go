package e2e

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBoxSSH stands in for the desk's ssh to its Box. It never runs the line it is sent: it keeps the line, decoded as
// the Box would read it, and answers as the Box would, so the desk's own files show whether anything ran on the desk.
const fakeBoxSSH = "#!/bin/bash.real\n" +
	"b=$(printf '%s' \"$2\" | sed -n 's/.*echo \\([A-Za-z0-9+/=]*\\) | base64 -d.*/\\1/p')\n" +
	"line=$(printf '%s' \"$b\" | base64 -d)\n" +
	"printf '%s\\0' \"$line\" >> /tmp/box-lines\n" +
	"[ \"$line\" != true ] || exit 0\n" +
	"if [ -e /tmp/box-fails ]; then echo 'bash: line 1: openwiki: command not found' >&2; exit 127; fi\n" +
	"read -r req\n" +
	"echo '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"serverInfo\":{\"name\":\"fake\",\"version\":\"1\"}}}'\n"

// launchScript runs the claude launcher on the desk with a stub claude, a port 2222 that answers as a started Box's,
// and a portal that keeps the body of a tool note. It prints the config the launcher wrote, the lines sent to the Box
// and the note, each in base64, and whether /tmp/pwned exists on the desk.
const launchScript = "mkdir -p /desk/log /tmp/stub && printf '#!/bin/sh\\ncp ~/.claude/moor-mcp.json /tmp/mcp.json\\n' > /tmp/stub/claude && chmod +x /tmp/stub/claude\n" +
	"[ -z \"$FAIL\" ] || touch /tmp/box-fails\n" +
	"node -e \"require('net').createServer(s => s.end()).listen(2222)\" &\n" +
	"node -e \"require('http').createServer((q, r) => { let b = ''; q.on('data', d => b += d); q.on('end', () => { require('fs').writeFileSync('/tmp/note', q.url + ' ' + q.headers.authorization + ' ' + b); r.end() }) }).listen(8099)\" &\n" +
	"sleep 1; echo notes > /tmp/i.md\n" +
	"PATH=/tmp/stub:$PATH MOOR_INSTRUCTIONS=/tmp/i.md TASK_PROMPT=p MOOR_TASK_TOKEN=tok MOOR_MCP_URL=http://portal/mcp MOOR_PORTAL=http://127.0.0.1:8099 MOOR_TASK=7 BOX_SSH=node@127.0.0.1 /usr/local/lib/harness/claude\n" +
	"echo \"mcp $(base64 -w0 /tmp/mcp.json)\"; echo \"box $(base64 -w0 /tmp/box-lines 2>/dev/null)\"; echo \"note $(base64 -w0 /tmp/note 2>/dev/null)\"\n" +
	"[ -e /tmp/pwned ] && echo pwned || echo clean\n"

type launched struct {
	config    map[string]map[string]json.RawMessage
	raw, note string
	boxLines  []string
	pwned     bool
}

func launchClaude(t *testing.T, env ...string) launched {
	t.Helper()
	dir := t.TempDir()
	ssh := filepath.Join(dir, "box-ssh")
	must(t, os.WriteFile(ssh, []byte(fakeBoxSSH), 0o755))
	args := []string{"run", "--rm", "-v", ssh + ":/usr/local/bin/box-ssh:ro", "--entrypoint", "bash.real"}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	out, err := runCmd("docker", append(args, image("desk"), "-c", launchScript)...)
	if err != nil {
		t.Fatalf("the launcher: %v: %s", err, out)
	}
	var l launched
	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(line, " ")
		b, _ := base64.StdEncoding.DecodeString(val)
		switch key {
		case "mcp":
			l.raw = string(b)
			must(t, json.Unmarshal(b, &l.config))
		case "box":
			l.boxLines = strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		case "note":
			l.note = string(b)
		case "pwned":
			l.pwned = true
		}
	}
	return l
}

// The run line reaches the Box byte for byte and the config holds it byte for byte; the desk never evaluates it.
func TestTheClaudeLauncherLoadsTheDeclaredToolThroughTheBoxAndNeverRunsItsLineOnTheDesk(t *testing.T) {
	dockerTest(t)
	run := "cd '/workspace/site' && echo \"a\" 'b' \\ $(touch /tmp/pwned) `touch /tmp/pwned`; touch /tmp/pwned"
	l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN="+run)
	if l.pwned {
		t.Fatal("the desk has /tmp/pwned: the run line ran on the desk")
	}
	var wiki struct {
		Type, Command string
		Args          []string
		Env           map[string]string
	}
	must(t, json.Unmarshal(l.config["mcpServers"]["wiki"], &wiki))
	if wiki.Type != "stdio" || wiki.Command != "/usr/bin/bash" || len(wiki.Args) != 2 || wiki.Args[0] != "-c" || wiki.Args[1] != run || wiki.Env["MOOR_BOX_ONLY"] != "1" {
		t.Errorf("the wiki entry is %+v, want /usr/bin/bash -c with the run line as is and MOOR_BOX_ONLY: %s", wiki, l.raw)
	}
	if _, ok := l.config["mcpServers"]["moor"]; !ok {
		t.Errorf("moor's own server is gone: %s", l.raw)
	}
	if len(l.boxLines) != 2 || l.boxLines[0] != "true" || l.boxLines[1] != run {
		t.Errorf("the Box was sent %q, want the start check and the run line as is", l.boxLines)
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
}

// A run line shaped as one the desk keeps, a reader or Cursor's state marker, still goes only to the Box.
func TestADeclaredToolLineTheDeskWouldKeepStillGoesToTheBox(t *testing.T) {
	dockerTest(t)
	for _, run := range []string{"cd '/workspace' && cat /etc/hostname", "cd '/workspace' && touch /tmp/pwned __CURSOR_STATE_MARKER__", "publish /tmp/x done"} {
		l := launchClaude(t, "MOOR_TOOL=wiki", "MOOR_TOOL_RUN="+run)
		if l.pwned || len(l.boxLines) != 2 || l.boxLines[1] != run {
			t.Errorf("%q: the Box was sent %q and the desk has /tmp/pwned: %v, want the line in the Box alone", run, l.boxLines, l.pwned)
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
	if len(l.boxLines) != 1 || l.boxLines[0] != "" {
		t.Errorf("the Box was sent %q at start, want nothing", l.boxLines)
	}
}
