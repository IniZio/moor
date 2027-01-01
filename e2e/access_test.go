package e2e

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// apiKey and ghKey are the synthetic values of the test's credentials. They are never printed: checks count them.
const (
	apiKey = "synthetic-key-4e1f0c9a7d"
	ghKey  = "synthetic-gh-0b7c55e1a2"
)

// accessDoc reaches GitHub's API on port 80, so the fake upstream answers it in plain HTTP. Its allow lists the
// REST merge, which the proxy refuses whatever the rules say.
const accessDoc = `rules:
  shop:
    hosts: ["shop-api.test:80", secure-api.test]
    credential: shop
    inject: {header: X-Api-Key, form: "{secret}"}
    allow: ["GET /hello", "GET /"]
    ask: ["DELETE /items/*"]
  github-api:
    hosts: ["api.github.com:80"]
    credential: github
    inject: {header: Authorization, form: "token {secret}"}
    allow: ["POST /graphql", "GET /repos/{repo}/**", "PUT /repos/{repo}/pulls/*/merge"]
    graphql_mutations: [createPullRequest]
    box_env: {GH_TOKEN: placeholder, GH_REPO: "{repo}"}
  pages:
    hosts: [open-page.test]
    allow: "*"
  tools:
    hosts: [tools-api.test]
    credential: shop
    inject: {header: X-Api-Key, form: "{secret}"}
    allow: "*"
`

// handedOut holds the addresses gatewayAddr gave, so two tests that run side by side never get the same one.
var handedOut = struct {
	sync.Mutex
	addrs map[string]bool
}{addrs: map[string]bool{}}

// lowestPort is where gatewayAddr starts looking, above the ports services are commonly given.
const lowestPort = 10000

// gatewayAddr is a free address on the Docker bridge's gateway, which a task's proxies reach from their
// egress network, so they can read the policy from a portal on this host. The portal binds it seconds later, so
// the port lies below the host's ephemeral range: the kernel hands out ports from that range to any socket that
// asks for one, and Docker publishes a container's port from it, so a free port there can be taken before then.
func gatewayAddr(t *testing.T) string {
	t.Helper()
	gw := strings.TrimSpace(mustRun(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	must(t, err)
	ephemeral, err := strconv.Atoi(strings.Fields(string(b))[0])
	must(t, err)
	if ephemeral <= lowestPort {
		t.Fatalf("the ephemeral range starts at %d, which leaves no port between %d and it", ephemeral, lowestPort)
	}
	handedOut.Lock()
	defer handedOut.Unlock()
	for {
		addr := net.JoinHostPort(gw, strconv.Itoa(lowestPort+rand.IntN(ephemeral-lowestPort)))
		if handedOut.addrs[addr] {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if errors.Is(err, syscall.EADDRINUSE) {
			continue
		}
		must(t, err)
		_ = ln.Close()
		handedOut.addrs[addr] = true
		return addr
	}
}

func mustRun(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := runCmd(name, args...)
	if err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
	return out
}

// upstream starts the fake upstream and joins it to the task's egress network under the hosts the test
// names, once the runner has made that network.
func upstream(t *testing.T, dir, prefix string, id domain.TaskID) string {
	t.Helper()
	bin := compiled(t, "./testdata/upstream", []string{"CGO_ENABLED=0"})
	name := prefix + "-upstream"
	mustRun(t, "docker", "run", "-d", "--name", name, "--network", "none",
		"-v", bin+":/upstream:ro", "alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f", "/upstream")
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", name) })
	mustRun(t, "docker", "network", "disconnect", "none", name)
	mustRun(t, "docker", "network", "connect", "--alias", "shop-api.test", "--alias", "secure-api.test", "--alias", "later-api.test",
		"--alias", "open-page.test", "--alias", "api.github.com", "--alias", "tools-api.test", "--alias", "advisory.test", prefix+"-"+string(id)+"-egress", name)
	return name
}

// inBox runs a shell line in the Box the way the agent does: bash -c in the desk, carried into the Box. It gives the
// line's stdout alone, since a Box start slower than a tick says so on stderr.
func inBox(t *testing.T, box, line string) string {
	t.Helper()
	desk := strings.TrimSuffix(box, "-box") + "-desk"
	out, _ := exec.Command("docker", "exec", "-e", "BOX_SSH=rootless@"+box, desk, "bash", "-c", line).Output()
	return strings.TrimSpace(string(out))
}

func TestTheBoxReachesOnlyWhatThePolicyAllowsAndNeverHoldsAValue(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	pt := &portal{bin: build(t, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, "cmd/runner")
	prefix := "moore2a-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, gitKey)
	pt.start(t)
	pt.saveSettings(t, src.settings(accessDoc, ""), checkoutSecret, map[string]string{"shop/value": apiKey, "github/value": ghKey})
	mid := joined(t, pt, runnerBin, dir+"/runner.key")
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", dir + "/runner.key", "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })

	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	svc := task.New(db, clock{}, standinTasks)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Call the shop API", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	up, box := upstream(t, dir, prefix, id), prefix+"-"+string(id)+"-box"

	t.Run("an allowed host gets the connection value on the wire", func(t *testing.T) { valueOnTheWire(t, box, up) })
	if t.Failed() {
		out, _ := runCmd("docker", "logs", "--tail", "30", prefix+"-"+string(id)+"-boxproxy")
		t.Fatalf("Box egress proxy log:\n%s\ncurl:\n%s", out, inBox(t, box, "curl -sv http://shop-api.test/hello 2>&1 | grep -v -i x-api-key"))
	}
	t.Run("an intercepted host is trusted in the Box", func(t *testing.T) { intercepted(t, box) })
	t.Run("each tool trusts the proxy with no setting of its own", func(t *testing.T) { toolsTrust(t, box) })
	t.Run("the browser opens allowed HTTPS pages and is refused the rest", func(t *testing.T) { browser(t, pt, box, id) })
	t.Run("a path the rule does not list is refused", func(t *testing.T) { pathRefused(t, box) })
	t.Run("an ask entry is blocked, then allowed live", func(t *testing.T) { askedThenAllowed(t, pt, box, id) })
	t.Run("an unlisted host is refused and allowed without a restart", func(t *testing.T) { refusedThenAllowed(t, pt, box, id) })
	t.Run("an agent's narrowing of the Box's lines refuses the removed host within one poll", func(t *testing.T) { agentNarrows(t, pt, box, id) })
	t.Run("a pull request passes and a merge never does", func(t *testing.T) { mergeRefused(t, pt, box, up, id) })
	t.Run("a host the task spec lists is reached with no org rule", func(t *testing.T) { specHost(t, db, svc, box, up, id) })
	t.Run("the Box holds no trace of any value", func(t *testing.T) { noTrace(t, box) })
	t.Run("the Box cannot open the desk proxy", func(t *testing.T) { deskProxyClosed(t, box, prefix+"-"+string(id)+"-deskproxy") })

	cancelAccessTask(t, svc, up, prefix, id)
}

// cancelAccessTask removes the fake upstream and cancels the task, and waits for its containers to go.
func cancelAccessTask(t *testing.T, svc *task.Service, up, prefix string, id domain.TaskID) {
	mustRun(t, "docker", "rm", "-f", up)
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(id))) == 0 })
}

// curlTry is one curl of the allowed host, with the clock at both ends and what curl printed: the response headers,
// then the status.
type curlTry struct {
	sent, back time.Time
	out        string
}

// stamp prints a time at nanosecond precision in UTC, the form docker logs -t uses, so the two read side by side.
func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// valuesHidden swaps the synthetic values for a name, so a log can be printed and still show whether a value was on a line.
var valuesHidden = strings.NewReplacer(apiKey, "<shop value>", ghKey, "<github value>")

func valueOnTheWire(t *testing.T, box, up string) {
	var tries []curlTry
	if !waitFor(30*time.Second, func() bool {
		try := curlTry{sent: time.Now().UTC()}
		try.out = inBox(t, box, `curl -s -D - -o /dev/null -w 'status=%{http_code}' http://shop-api.test/hello`)
		try.back = time.Now().UTC()
		tries = append(tries, try)
		return strings.HasSuffix(try.out, "status=200")
	}) {
		t.Fatalf("timed out after 30s waiting for the proxy reading the policy\n%s", describeTries(tries))
	}
	logs := mustRun(t, "docker", "logs", "-t", up)
	read := time.Now().UTC()
	n := strings.Count(logs, "host=shop-api.test key="+apiKey)
	if n == 1 {
		return
	}
	// The upstream writes each log line straight to stderr before it answers, so the line is out of its process when
	// curl returns. A second read after a pause says whether Docker only showed it late.
	time.Sleep(2 * time.Second)
	again := mustRun(t, "docker", "logs", "-t", up)
	proxy := strings.TrimSuffix(box, "-box") + "-boxproxy"
	proxyLog, _ := runCmd("docker", "logs", "-t", proxy)
	t.Fatalf("the upstream saw the connection value on %d requests, want 1\n%s\nupstream log, docker logs -t, read at %s:\n%s\n"+
		"the same log read 2s later: the value on %d requests\n"+
		"Box proxy log, docker logs -t, read at %s. It logs no line per request, so whether it attached the value is not in it:\n%s",
		n, describeTries(tries), stamp(read), valuesHidden.Replace(logs),
		strings.Count(again, "host=shop-api.test key="+apiKey), stamp(time.Now()), valuesHidden.Replace(proxyLog))
}

// describeTries lists each curl with the time it was sent and came back, its status and its response headers.
func describeTries(tries []curlTry) string {
	var b strings.Builder
	for i, try := range tries {
		fmt.Fprintf(&b, "curl %d sent %s, back %s (%s):\n", i+1, stamp(try.sent), stamp(try.back), try.back.Sub(try.sent))
		for _, line := range strings.Split(try.out, "\n") {
			b.WriteString("    " + strings.TrimRight(line, "\r") + "\n")
		}
	}
	return b.String()
}

// intercepted fetches a host with a connection over HTTPS. The proxy intercepts it and cannot verify the fake
// upstream's own certificate, so a 502 here means the Box trusted the proxy's certificate.
func intercepted(t *testing.T, box string) {
	if code := inBox(t, box, `curl -s -o /dev/null -w '%{http_code}' https://secure-api.test/`); code != "502" {
		t.Fatalf("an intercepted HTTPS request answered %q, want 502 from the proxy inside a trusted tunnel:\n%s", code, inBox(t, box, "curl -sv https://secure-api.test/ 2>&1 | tail -20"))
	}
}

// toolsTrust runs each tool against an intercepted host. A 502 comes after the handshake, so the tool trusted the proxy.
func toolsTrust(t *testing.T, box string) {
	const u = "https://tools-api.test"
	for name, line := range map[string]string{
		"git clone": "git clone -q " + u + "/r.git /tmp/tc",
		"git fetch": "git init -q /tmp/tf && git -C /tmp/tf fetch " + u + "/r.git",
		"git push":  "git init -q /tmp/tp && git -C /tmp/tp -c user.name=a -c user.email=a@b commit -q --allow-empty -m x && git -C /tmp/tp push " + u + "/r.git HEAD:x",
		"gh":        "GH_ENTERPRISE_TOKEN=x GH_NO_UPDATE_NOTIFIER=1 gh api --hostname tools-api.test /",
		"node":      "node -e 'fetch(\"" + u + "/\").then(r => console.log(r.status), e => console.log(e.cause))'",
		"npm":       "npm view --no-update-notifier --fetch-retries=0 --registry " + u + "/ left-pad",
		"python":    "python -c 'import urllib.request as r\ntry: r.urlopen(\"" + u + "/\")\nexcept r.HTTPError as e: print(e.code)'",
		"pip":       "python -m pip download -vv --disable-pip-version-check --retries 0 --no-deps -d /tmp/pd --index-url " + u + "/simple/ left-pad",
		"uv":        "echo left-pad | UV_HTTP_RETRIES=0 uv pip compile --index-url " + u + "/simple/ -",
	} {
		if out := inBox(t, box, line+" 2>&1"); !strings.Contains(out, "502") {
			t.Errorf("%s through the proxy printed:\n%s\nwant the proxy's 502", name, out)
		}
	}
}

// browse opens url in a fresh agent-browser session in the Box and returns what open printed and the page's text.
func browse(t *testing.T, box, session, flags, url string) (string, string) {
	t.Helper()
	open := inBox(t, box, flags+" agent-browser --session "+session+" open "+url+" 2>&1; echo rc=$?")
	text := inBox(t, box, flags+" agent-browser --session "+session+" get text body 2>&1; agent-browser --session "+session+" close >/dev/null 2>&1")
	return open, text
}

// browser opens HTTPS pages the way an agent does. The proxy decrypts every host and cannot verify the fake
// upstream's self-signed certificate, so an allowed page is the proxy's 502, served under the proxy's certificate: it
// loads only if Chromium trusts that certificate. A full session on a page open to every request leaves the task no
// blocked row. The intercepted page's own favicon request is outside that rule, so the session runs before it. The
// unlisted host's page is the refusal's four lines, and the task gets a blocked row.
func browser(t *testing.T, pt *portal, box string, id domain.TaskID) {
	quietSession(t, pt, box, id)
	open, text := browse(t, box, "intercept", "", "https://secure-api.test/")
	if !strings.HasSuffix(open, "rc=0") || !strings.HasPrefix(text, "the proxy could not reach the upstream") {
		t.Errorf("the intercepted page opened as %q with text %q, want the proxy's 502 page", open, text)
	}
	open, text = browse(t, box, "refused", "", "https://unlisted-page.test/")
	if !strings.HasSuffix(open, "rc=0") || !strings.HasPrefix(text, "moor refused GET https://unlisted-page.test/\nhost unlisted-page.test: ") {
		t.Errorf("the unlisted page opened as %q with text %q, want the refusal's four lines", open, text)
	}
	if row := waitBlocked(t, pt, id, "unlisted-page.test GET /"); row.Reason != "host_not_allowed" {
		t.Errorf("the unlisted page's blocked request is %+v", row)
	}
}

// quietSession runs the whole of an agent's visit to an allowed page, open, click, screenshot, and keeps the browser
// up past Chromium's startup retries. Nothing the browser does on its own may reach the proxy and show as a blocked
// request, so the task has none.
func quietSession(t *testing.T, pt *portal, box string, id domain.TaskID) {
	t.Helper()
	flags := "agent-browser --session quiet "
	steps := flags + "open https://open-page.test/ 2>&1 && " + flags + "click body 2>&1 && " + flags + "screenshot /tmp/quiet.png 2>&1; echo rc=$?; sleep 20; " + flags + "close >/dev/null 2>&1"
	if out := inBox(t, box, steps); !strings.HasSuffix(out, "rc=0") {
		t.Fatalf("the quiet session ended with %q, want rc=0", out)
	}
	var snap struct {
		Blocked []blockedRow `json:"blocked_requests"`
	}
	pt.call(t, "GET", "/api/tasks/"+string(id), nil, &snap)
	if len(snap.Blocked) != 0 {
		t.Errorf("a session on allowed pages left %d blocked requests, want none: %+v", len(snap.Blocked), snap.Blocked)
	}
}

type blockedRow struct {
	ID       int64  `json:"id"`
	Request  string `json:"request"`
	Reason   string `json:"reason"`
	Detail   string `json:"detail"`
	Decision string `json:"decision"`
}

// blockedRow waits for the task's blocked request that reads as request.
func waitBlocked(t *testing.T, pt *portal, id domain.TaskID, request string) blockedRow {
	t.Helper()
	var snap struct {
		Blocked []blockedRow `json:"blocked_requests"`
	}
	var row blockedRow
	eventually(t, 30*time.Second, "the blocked request "+request+" on the task", func() bool {
		pt.call(t, "GET", "/api/tasks/"+string(id), nil, &snap)
		for _, b := range snap.Blocked {
			if b.Request == request {
				row = b
				return true
			}
		}
		return false
	})
	return row
}

// allowTry is an Allow choice and the command line whose next attempt in the Box should then answer 200.
type allowTry struct{ action, line string }

// allowLive chooses the Allow action on the row and waits for the next attempt of the line in the Box to answer 200.
func allowLive(t *testing.T, pt *portal, box string, id domain.TaskID, row blockedRow, try allowTry) {
	action, line := try.action, try.line
	t.Helper()
	var allowed map[string]any
	pt.call(t, "POST", "/api/tasks/"+string(id)+"/blocked/"+strconv.FormatInt(row.ID, 10), map[string]string{"action": action}, &allowed)
	at := time.Now()
	eventually(t, 10*time.Second, "the next attempt passing", func() bool { return inBox(t, box, line) == "200" })
	t.Logf("Allow, %s on %s answered %v; the next request passed %s later, with no restart", action, row.Request, allowed, time.Since(at).Round(10*time.Millisecond))
}

func pathRefused(t *testing.T, box string) {
	out := inBox(t, box, `curl -s -D - http://shop-api.test/other`)
	if !strings.Contains(out, " 403 ") || !strings.Contains(strings.ToLower(out), "x-deny-reason: request_not_allowed") {
		t.Fatalf("an unlisted path answered:\n%s", out)
	}
}

func askedThenAllowed(t *testing.T, pt *portal, box string, id domain.TaskID) {
	line := `curl -s -o /dev/null -w '%{http_code}' -X DELETE http://shop-api.test/items/3`
	out := inBox(t, box, `curl -s -D - -X DELETE http://shop-api.test/items/3`)
	if !strings.Contains(out, " 403 ") || !strings.Contains(strings.ToLower(out), "x-deny-reason: needs_approval") {
		t.Fatalf("an ask entry answered:\n%s", out)
	}
	allowLive(t, pt, box, id, waitBlocked(t, pt, id, "shop-api.test:80 DELETE /items/3"), allowTry{"allow_task", line})
}

func refusedThenAllowed(t *testing.T, pt *portal, box string, id domain.TaskID) {
	out := inBox(t, box, `curl -s -D - http://later-api.test/x`)
	if !strings.Contains(out, " 403 ") || !strings.Contains(strings.ToLower(out), "x-deny-reason: host_not_allowed") || !strings.Contains(out, "moor refused GET http://later-api.test/x\n") {
		t.Fatalf("the unlisted host answered:\n%s", out)
	}
	allowLive(t, pt, box, id, waitBlocked(t, pt, id, "later-api.test:80 GET /x"), allowTry{"allow_box", `curl -s -o /dev/null -w '%{http_code}' http://later-api.test/x`})
}

// agentNarrows has the agent propose its Box's lines without later-api.test, which Allow for this Box added, and the
// proxy refuses that host again at its next policy read, with no person.
func agentNarrows(t *testing.T, pt *portal, box string, id domain.TaskID) {
	args := map[string]any{"why": "Drop later-api.test", "target": "box", "text": "permissions:\n  hosts: []\n"}
	if out := callTool(t, mcpEndpoint(pt, id), taskToken(t, id), "propose", args); !strings.HasPrefix(out, "Took effect: ") {
		t.Fatalf("the narrowing answered %q", out)
	}
	line := `curl -s -o /dev/null -w '%{http_code}' http://later-api.test/x`
	eventually(t, 10*time.Second, "the proxy refusing the removed host", func() bool { return inBox(t, box, line) == "403" })
}

// graphQL posts a GraphQL document from the Box with gh's token, the placeholder its environment holds.
func graphQL(t *testing.T, box, query string) string {
	t.Helper()
	body := strconv.Quote(query)
	return inBox(t, box, `curl -s -D - -X POST -H "Authorization: token $GH_TOKEN" -H 'Content-Type: application/json' `+
		`--data '{"query":`+body+`,"variables":{}}' http://api.github.com/graphql`)
}

// pullRequestPasses sends createPullRequest with the Box's placeholder token, and the upstream gets the value.
func pullRequestPasses(t *testing.T, box, up string) {
	t.Helper()
	if env := inBox(t, box, `echo "$GH_TOKEN $GH_REPO"`); env != "moor-placeholder-github-api example-org/shop-web" {
		t.Fatalf("the Box's gh variables are %q", env)
	}
	if out := graphQL(t, box, `mutation PullRequestCreate { createPullRequest(input: {}) { clientMutationId } }`); !strings.Contains(out, " 200 ") {
		t.Fatalf("createPullRequest answered:\n%s", out)
	}
	if n := strings.Count(mustRun(t, "docker", "logs", up), "auth=token "+ghKey+" method=POST path=/graphql"); n != 1 {
		t.Fatalf("the upstream saw the GitHub value on %d GraphQL requests, want 1", n)
	}
}

func mergeRefused(t *testing.T, pt *portal, box, up string, id domain.TaskID) {
	pullRequestPasses(t, box, up)
	merge := graphQL(t, box, `mutation PullRequestCreate { createPullRequest: mergePullRequest(input: {}) { clientMutationId } }`)
	rest := inBox(t, box, `curl -s -D - -X PUT -H "Authorization: token $GH_TOKEN" http://api.github.com/repos/example-org/shop-web/pulls/1/merge`)
	for name, out := range map[string]string{"the merge mutation": merge, "the REST merge": rest} {
		if !strings.Contains(out, " 403 ") || !strings.Contains(strings.ToLower(out), "x-deny-reason: merge_not_allowed") || !strings.Contains(out, "merging is not allowed from a task") {
			t.Fatalf("%s answered:\n%s", name, out)
		}
	}
	if !strings.Contains(merge, "mergePullRequest") {
		t.Fatalf("the merge refusal does not name the field:\n%s", merge)
	}
	row := waitBlocked(t, pt, id, "api.github.com:80 POST /graphql")
	if row.Reason != "merge_not_allowed" || !strings.Contains(row.Detail, "mergePullRequest") {
		t.Fatalf("the merge's blocked request is %+v", row)
	}
	if n := strings.Count(mustRun(t, "docker", "logs", up), "path=/repos/example-org/shop-web/pulls/1/merge"); n != 0 {
		t.Fatalf("the REST merge reached the upstream %d times", n)
	}
}

// noTrace counts the values in the Box's environment, its processes and its files. The values go to grep on
// stdin, so the search leaves no trace of its own.
func noTrace(t *testing.T, box string) {
	seen := inBox(t, box, `env; ps -eo args; cat /proc/[0-9]*/environ 2>/dev/null | tr '\0' '\n'`)
	if n := strings.Count(seen, apiKey) + strings.Count(seen, ghKey); n != 0 || !strings.Contains(seen, "HTTPS_PROXY") || !strings.Contains(seen, "GH_TOKEN=moor-placeholder") {
		t.Fatalf("the values show %d times in the Box's environment and processes", n)
	}
	cmd := exec.Command("docker", "exec", "-i", "-u", "0", box, "grep", "-rlsF", "-D", "skip", "-f", "-", "/", "--exclude-dir=proc", "--exclude-dir=sys", "--exclude-dir=dev")
	cmd.Stdin = strings.NewReader(apiKey + "\n" + ghKey + "\n")
	out, err := cmd.CombinedOutput()
	if files := strings.Fields(string(out)); len(files) != 0 {
		t.Fatalf("%d files in the Box hold the value: %v", len(files), files)
	}
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("the file search did not run to a clean no-match: %v", err)
	}
	control := exec.Command("docker", "exec", "-i", "-u", "0", box, "grep", "-rlsF", "-D", "skip", "-f", "-", "/", "--exclude-dir=proc", "--exclude-dir=sys", "--exclude-dir=dev")
	control.Stdin = strings.NewReader("nsenter -U --preserve-credentials\n")
	if out, err := control.CombinedOutput(); err != nil || !strings.Contains(string(out), "ns-shell") {
		t.Fatalf("the same search does not find a string the Box's files hold, so it proves nothing: %v: %s", err, out)
	}
}

func deskProxyClosed(t *testing.T, box, deskProxy string) {
	ips := strings.Fields(mustRun(t, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", deskProxy))
	if len(ips) != 2 {
		t.Fatalf("desk proxy addresses %v", ips)
	}
	for _, ip := range ips {
		if out, err := runCmd("docker", "exec", box, "curl", "-sS", "-m", "3", "--noproxy", "*", "http://"+ip+":8080/"); err == nil {
			t.Errorf("the Box opened the desk proxy at %s: %s", ip, out)
		}
	}
}

// specHost applies a change of the task's own spec that lists advisory.test, which no org rule names, and the Box
// reaches it with no credential at the proxy's next policy read.
func specHost(t *testing.T, db *store.Store, svc *task.Service, box, up string, id domain.TaskID) {
	get := `curl -s -o /dev/null -w '%{http_code}' http://advisory.test/advisories`
	if code := inBox(t, box, get); code != "403" {
		t.Fatalf("before the spec lists it, advisory.test answered %s, want 403", code)
	}
	v1, err := db.LatestTaskSpec(context.Background(), domain.OwnSpecFile(id))
	must(t, err)
	text := strings.Replace(v1.Text, "permissions:\n", "permissions:\n  hosts:\n    - advisory.test:80\n", 1)
	if text == v1.Text {
		t.Fatalf("the own spec has no permissions to add a host under:\n%s", v1.Text)
	}
	grants := []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	_, err = svc.ApplySpec(context.Background(), id, domain.TaskSpecWrite{File: domain.OwnSpecFile(id), Base: v1.N, Text: text, By: "Mia"}, grants, domain.Sight{})
	must(t, err)
	eventually(t, 30*time.Second, "the proxy reading the spec's host", func() bool { return inBox(t, box, get) == "200" })
	logs := mustRun(t, "docker", "logs", up)
	if !strings.Contains(logs, "host=advisory.test key= auth= method=GET path=/advisories") {
		t.Fatalf("the upstream never saw a credential-free GET of advisory.test:\n%s", logs)
	}
}
