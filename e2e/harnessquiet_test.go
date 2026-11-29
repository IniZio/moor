package e2e

import (
	"strings"
	"testing"
)

const recorder = `const net = require('net');
net.createServer(s => {
  s.once('data', d => { console.log(d.toString().split('\r\n')[0]); s.end('HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n'); });
  s.on('error', () => {});
}).listen(8899, '127.0.0.1');`

// A first interactive launch of the CLI asks downloads.claude.ai and then github.com, two blocked rows on every task.
func TestTheClaudeLauncherMakesNoRequestsOfItsOwnBeyondTheModel(t *testing.T) {
	dockerTest(t)
	script := "cat > /tmp/recorder.js <<'JS'\n" + recorder + "\nJS\n" +
		"node /tmp/recorder.js > /tmp/requests.log &\nsleep 1\n" +
		"MOOR_INSTRUCTIONS=/dev/null TASK_PROMPT=hello timeout 40 script -qec /usr/local/lib/harness/claude /dev/null </dev/null >/dev/null 2>&1\n" +
		"cat /tmp/requests.log"
	out, err := runCmd("docker", "run", "--rm", "--entrypoint", "/usr/bin/bash.real",
		"-e", "ANTHROPIC_API_KEY=sk-ant-synthetic-0123456789abcdef", "-e", "GIT_SSH_COMMAND=false",
		"-e", "HTTPS_PROXY=http://127.0.0.1:8899", "-e", "HTTP_PROXY=http://127.0.0.1:8899",
		image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	if !strings.Contains(out, "CONNECT api.anthropic.com:443") {
		t.Fatalf("the CLI never reached for the model, so the window proves nothing: %q", out)
	}
	for _, host := range []string{"downloads.claude.ai", "github.com"} {
		if strings.Contains(out, "CONNECT "+host) {
			t.Errorf("the CLI asked for %s on its own", host)
		}
	}
}
