//go:build realrun

package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// The evidence run: a real harness works a pull request task that a signed webhook started, against a local copy of
// a repository and a fake GitHub that the Box reaches as api.github.com. MOOR_EVIDENCE_PR is the pull request as JSON
// (number, title, body, branch), and the bare repository holds refs/pull/N/head.

type evidencePR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Branch string `json:"branch"`
	Author string `json:"author"`
}

// seedRules are the deployed seed's public hosts, model and API rules.
const seedRules = `  npm:
    hosts: [registry.npmjs.org]
    allow: "*"
  pypi:
    hosts: [pypi.org, files.pythonhosted.org]
    allow: "*"
  go-modules:
    hosts: [proxy.golang.org, sum.golang.org]
    allow: "*"
  crates:
    hosts: [crates.io, static.crates.io, index.crates.io]
    allow: "*"
  docker-hub:
    hosts: [registry-1.docker.io, auth.docker.io, production.cloudflare.docker.com]
    allow: "*"
  github-downloads:
    hosts: [objects.githubusercontent.com, release-assets.githubusercontent.com, raw.githubusercontent.com, codeload.github.com]
    allow: "*"
  github-releases:
    hosts: [github.com]
    allow: ["GET /*/*/releases/download/**", "GET /*/*/archive/**"]
  osv:
    hosts: [api.osv.dev]
    allow: "*"
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: "*"
    box_env: {CLAUDE_CODE_OAUTH_TOKEN: placeholder}
  github-api:
    hosts: [api.github.com]
    credential: github
    inject: {header: Authorization, form: "token {secret}"}
    allow:
      - "GET /repos/{repo}/**"
      - "GET|POST /repos/{repo}/pulls"
      - "POST /graphql"
    ask:
      - "DELETE /repos/{repo}/**"
    graphql_mutations: [createPullRequest, updatePullRequest, addComment, updateIssueComment]
    box_env: {GH_TOKEN: placeholder, GH_REPO: "{repo}"}
`

func TestEvidenceForAPullRequest(t *testing.T) {
	prJSON := os.Getenv("MOOR_EVIDENCE_PR")
	if prJSON == "" {
		t.Skip("the evidence run needs MOOR_EVIDENCE_PR")
	}
	var pr evidencePR
	must(t, json.Unmarshal([]byte(prJSON), &pr))
	rig := startEvidenceRig(t, nil)
	head := strings.TrimSpace(mustRun(t, "docker", "exec", rig.src.name, "git", "--git-dir", rig.gitPath(), "rev-parse", fmt.Sprintf("refs/pull/%d/head", pr.Number)))
	rig.fake.AddPullRequest(githubtest.PullRequest{Repo: rig.repo, Number: pr.Number, Title: pr.Title, Body: pr.Body, Author: pr.Author, SHA: head, Branch: pr.Branch})
	t0 := time.Now()
	id := domain.TaskID(deliverPullRequest(t, rig.pt, rig.repo, pr, head))
	rig.work(t, id, t0, "head="+head)
}

// evidenceRig is the portal, a runner and the git server that one real task runs on, with the fake GitHub that the
// Box reaches as api.github.com. MOOR_EVIDENCE_GIT is a bare repository, MOOR_EVIDENCE_HOME the team home with the
// specs, MOOR_EVIDENCE_REPO the repository's full name, and MOOR_EVIDENCE_PREFIX what its Docker names start with. It saves what the run made in MOOR_REALRUN_OUT and stops
// the task past MOOR_EVIDENCE_LIMIT.
type evidenceRig struct {
	pt                     *portal
	db                     *store.Store
	fake                   *githubtest.Fake
	src                    repoSource
	dir, prefix, apiAddr   string
	repo, home, out, token string
	limit                  time.Duration
	logs                   []string
}

// startEvidenceRig starts the stack with the machine linked. front, when given, answers the Box's API calls before
// the fake GitHub does.
func startEvidenceRig(t *testing.T, front func(fake http.Handler) http.Handler) *evidenceRig {
	t.Helper()
	tokenFile := os.Getenv("MOOR_REALRUN_TOKEN_FILE")
	if os.Getenv(dockerEnv) != "1" || tokenFile == "" {
		t.Skip("the evidence run needs MOOR_TEST_DOCKER=1 and MOOR_REALRUN_TOKEN_FILE")
	}
	r := &evidenceRig{repo: os.Getenv("MOOR_EVIDENCE_REPO"), home: os.Getenv("MOOR_EVIDENCE_HOME"), out: os.Getenv("MOOR_REALRUN_OUT"), dir: t.TempDir()}
	var err error
	if r.limit, err = time.ParseDuration(os.Getenv("MOOR_EVIDENCE_LIMIT")); err != nil {
		r.limit = 25 * time.Minute
	}
	raw, err := os.ReadFile(tokenFile)
	must(t, err)
	r.token = strings.TrimSpace(string(raw))
	dsn := pgtest.SchemaDSN(t)
	r.prefix = os.Getenv("MOOR_EVIDENCE_PREFIX")
	if r.prefix == "" {
		r.prefix = "moorev2"
	}
	r.prefix += "-" + randHex(t, 3)
	t.Cleanup(func() {
		if left := leftBehind(t, r.prefix); len(left) > 0 {
			t.Logf("removed: %v", left)
		}
	})
	r.src = evidenceSource(t, r.dir, r.prefix, os.Getenv("MOOR_EVIDENCE_GIT"), r.repo)
	r.fake = githubtest.NewForTest(t)
	r.fake.SetDefaultBranch(r.repo, strings.TrimSpace(mustRun(t, "docker", "exec", r.src.name, "git", "--git-dir", r.gitPath(), "symbolic-ref", "--short", "HEAD")))
	keyFile, err := githubtest.WriteKey(r.dir)
	must(t, err)
	target, err := url.Parse(r.fake.URL())
	must(t, err)
	var api http.Handler = httputil.NewSingleHostReverseProxy(target)
	if front != nil {
		api = front(api)
	}
	caPEM, apiAddr := fakeAPIOverTLS(t, api)
	r.apiAddr = apiAddr
	proxyImage := trustingProxy(t, r.dir, r.prefix, caPEM)

	r.pt = &portal{bin: build(t, r.dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn, env: []string{"PORTAL_HOME_DIR=" + r.home}}
	runnerBin := build(t, r.dir, "cmd/runner")
	r.pt.start(t)
	r.pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": evidenceSettings(t, r.repo, r.src.addr, r.fake.URL(), keyFile, r.token)}, nil)
	keyPath := r.dir + "/runner.key"
	mid := joined(t, r.pt, runnerBin, keyPath)
	args := []string{"-portal", "ws://" + r.pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", r.prefix, "-harness", "claude"}
	for i, a := range r.src.runnerArgs() {
		if i > 0 && r.src.runnerArgs()[i-1] == "-proxy-image" {
			a = proxyImage
		}
		args = append(args, a)
	}
	rn := start(t, "runner", nil, runnerBin, args...)
	r.logs = []string{r.pt.p.log, rn.log}
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, r.pt, mid) == "linked" })
	r.db, err = store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(r.db.Close)
	return r
}

// saveLogs saves the shell commands the desk sent to the Box and the logs of the task's proxies, and returns their
// paths so the credential count covers them.
func (r *evidenceRig) saveLogs(t *testing.T, id domain.TaskID, desk string) []string {
	t.Helper()
	var saved []string
	save := func(name, text string) {
		p := filepath.Join(r.out, name)
		must(t, os.WriteFile(p, []byte(text), 0o600))
		saved = append(saved, p)
	}
	wrapper, _ := runCmd("docker", "exec", desk, "cat", "/desk/log/wrapper.log")
	save("wrapper.log", wrapper)
	names, _ := runCmd("docker", "ps", "-a", "--filter", "name="+r.prefix+"-"+string(id)+"-", "--format", "{{.Names}}")
	for _, n := range strings.Fields(names) {
		if strings.Contains(n, "proxy") {
			l, _ := runCmd("docker", "logs", n)
			save(strings.TrimPrefix(n, r.prefix+"-")+".log", l)
		}
	}
	return saved
}

// gitPath is the bare repository on the git server.
func (r *evidenceRig) gitPath() string { return "/srv/git/" + strings.ToLower(r.repo) + ".git" }

// work follows task id from t0 to its end, saves what it made, counts the credential and holds for a browser.
func (r *evidenceRig) work(t *testing.T, id domain.TaskID, t0 time.Time, note string) {
	t.Helper()
	status(t, r.out, fmt.Sprintf("portal=http://%s task=%s prefix=%s user-header=%s %s\n", r.pt.addr, id, r.prefix, userHeader, note))
	apiAlias(t, r.dir, r.prefix, id, r.apiAddr)
	eventually(t, 5*time.Minute, "the task running", taskIs(t, r.db, id, domain.Running))
	t.Logf("running after %s", time.Since(t0).Round(time.Second))
	ended, stopped := endOrStop(t, r.pt, r.db, id, r.limit)
	took := time.Since(t0).Round(time.Second)
	t.Logf("%s after %s (stopped at the limit: %v) %s", ended.State, took, stopped, ended.Failure)
	box, desk := r.prefix+"-"+string(id)+"-box", r.prefix+"-"+string(id)+"-desk"
	saveEvidence(t, r.pt, r.db, r.fake, id, r.out, fmt.Sprintf("state=%s took=%s stopped=%v failure=%q\n", ended.State, took, stopped, ended.Failure))
	if r.out != "" {
		refs, _ := runCmd("docker", "exec", r.src.name, "git", "--git-dir", r.gitPath(), "for-each-ref", "--format=%(refname) %(objectname:short) %(subject)")
		must(t, os.WriteFile(filepath.Join(r.out, "refs.txt"), []byte(refs), 0o600))
	}
	logs := r.logs
	if r.out != "" {
		logs = append(logs, r.saveLogs(t, id, desk)...)
	}
	absent(t, r.token, box, desk, logs)
	holdForABrowser(t, r.pt.addr, string(id))
}

// evidenceSource serves a copy of the bare repository at gitDir as repo, behind gitKey, under the lower-case path
// that checkouts ask for.
func evidenceSource(t *testing.T, dir, prefix, gitDir, repo string) repoSource {
	t.Helper()
	gw := strings.TrimSpace(mustRun(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	name := prefix + "-src"
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+gitKey))
	r := "/srv/git/" + strings.ToLower(repo) + ".git"
	seed := "set -e; mkdir -p $(dirname " + r + "); cp -a /seed " + r + "; chown -R root:root " + r + "; git -C " + r + " config http.receivepack true; exec /gitserver"
	mustRun(t, "docker", "run", "-d", "--name", name, "-p", gw+"::80", "-u", "0", "-e", "EXPECT_AUTH="+auth,
		"-v", gitServerBin(t, dir)+":/gitserver:ro", "-v", gitDir+":/seed:ro", "--entrypoint", "sh", image("desk"), "-c", seed)
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", name) })
	src := repoSource{name: name, addr: strings.TrimSpace(mustRun(t, "docker", "port", name, "80/tcp"))}
	eventually(t, 30*time.Second, "the repository served", func() bool {
		o, _ := runCmd("docker", "exec", name, "git", "--git-dir", r, "rev-parse", "--verify", "-q", "HEAD")
		return strings.TrimSpace(o) != ""
	})
	return src
}

// evidenceSettings is the deployed seed pointed at the fake GitHub and the git server.
func evidenceSettings(t *testing.T, repo, gitAddr, api, keyFile, token string) string {
	t.Helper()
	key, err := os.ReadFile(keyFile)
	must(t, err)
	indented := "        " + strings.ReplaceAll(strings.TrimSpace(string(key)), "\n", "\n        ")
	return "repositories:\n  - " + repo + "\ncredentials:\n  github:\n    github_app:\n      app_id: 17\n      private_key: |\n" + indented +
		"\n      webhook_secret: " + hookSecret + "\n      api_url: " + api + "/\n  anthropic:\n    value: \"" + token + "\"\n  checkout:\n    value: " + gitKey +
		"\nrules:\n" + seedRules + extraRules(t) + "  github-git:\n    hosts: [\"" + gitAddr + "\"]\n    credential: checkout\n    inject: {basic_user: x-access-token}\n" +
		"    allow: [\"GET|POST /{repo}.git/**\"]\n    box_env:\n      GIT_AUTHOR_NAME: evidence-bot\n      GIT_AUTHOR_EMAIL: evidence-bot@example.org\n" +
		"      GIT_COMMITTER_NAME: evidence-bot\n      GIT_COMMITTER_EMAIL: evidence-bot@example.org\n"
}

// extraRules are the rules in the file MOOR_EVIDENCE_RULES, which a run adds to the seed's to try them.
func extraRules(t *testing.T) string {
	f := os.Getenv("MOOR_EVIDENCE_RULES")
	if f == "" {
		return ""
	}
	b, err := os.ReadFile(f)
	must(t, err)
	return string(b)
}

// fakeAPIOverTLS serves api over TLS as api.github.com on the bridge's gateway, under a CA it makes, and returns
// that CA and the address.
func fakeAPIOverTLS(t *testing.T, api http.Handler) ([]byte, string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	caTpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "evidence rig CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	must(t, err)
	ca, err := x509.ParseCertificate(caDER)
	must(t, err)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "api.github.com"}, DNSNames: []string{"api.github.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, ca, &leafKey.PublicKey, caKey)
	must(t, err)
	gw := strings.TrimSpace(mustRun(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	must(t, err)
	srv := &http.Server{
		Handler: api, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}, MinVersion: tls.VersionTLS12},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), ln.Addr().String()
}

// trustingProxy builds the proxy image with the rig's CA among its roots, so it verifies the fake API.
func trustingProxy(t *testing.T, dir, prefix string, caPEM []byte) string {
	t.Helper()
	ctx := filepath.Join(dir, "proxyimg")
	must(t, os.MkdirAll(ctx, 0o755))
	must(t, os.WriteFile(filepath.Join(ctx, "rig-ca.pem"), caPEM, 0o644))
	df := "FROM " + image("proxy") + "\nUSER 0\nCOPY rig-ca.pem /tmp/rig-ca.pem\nRUN cat /tmp/rig-ca.pem >> /etc/ssl/certs/ca-certificates.crt && rm /tmp/rig-ca.pem\nUSER 65534\n"
	must(t, os.WriteFile(filepath.Join(ctx, "Dockerfile"), []byte(df), 0o644))
	name := prefix + "-proxy:rig"
	mustRun(t, "docker", "build", "-q", "-t", name, ctx)
	t.Cleanup(func() { _, _ = runCmd("docker", "rmi", "-f", name) })
	return name
}

// apiAlias starts the forwarder and joins it to the task's egress network as api.github.com once the runner made it.
func apiAlias(t *testing.T, dir, prefix string, id domain.TaskID, apiAddr string) string {
	t.Helper()
	bin := dir + "/tcpfwd"
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/tcpfwd")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the forwarder: %v: %s", err, o)
	}
	name := prefix + "-ghapi"
	mustRun(t, "docker", "run", "-d", "--name", name, "--network", "none", "-e", "LISTEN=:443", "-e", "TARGET="+apiAddr,
		"-v", bin+":/tcpfwd:ro", "alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f", "/tcpfwd")
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", name) })
	egress := prefix + "-" + string(id) + "-egress"
	eventually(t, 5*time.Minute, "the egress network", func() bool {
		_, err := runCmd("docker", "network", "inspect", egress)
		return err == nil
	})
	mustRun(t, "docker", "network", "disconnect", "none", name)
	mustRun(t, "docker", "network", "connect", "--alias", "api.github.com", egress, name)
	return name
}

// deliverPullRequest sends GitHub's signed pull_request opened delivery and returns the task it started.
func deliverPullRequest(t *testing.T, pt *portal, repo string, pr evidencePR, head string) string {
	t.Helper()
	owner, name, _ := strings.Cut(repo, "/")
	html := "https://github.com/" + repo
	r := map[string]any{"full_name": repo, "name": name, "owner": map[string]any{"login": owner}, "html_url": html, "default_branch": "main"}
	body, _ := json.Marshal(map[string]any{
		"action": "opened", "number": pr.Number, "repository": r, "sender": map[string]any{"login": pr.Author},
		"pull_request": map[string]any{
			"number": pr.Number, "title": pr.Title, "body": pr.Body, "state": "open", "draft": false,
			"html_url": fmt.Sprintf("%s/pull/%d", html, pr.Number), "user": map[string]any{"login": pr.Author},
			"head": map[string]any{"sha": head, "ref": pr.Branch, "repo": r},
			"base": map[string]any{"ref": "main", "repo": r},
		},
	})
	mac := hmac.New(sha256.New, []byte(hookSecret))
	mac.Write(body)
	req, err := http.NewRequest(http.MethodPost, "http://"+pt.addr+"/hooks/github", bytes.NewReader(body))
	must(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-GitHub-Delivery", "ev-"+randHex(t, 4))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Tasks []string `json:"tasks"`
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusAccepted || json.Unmarshal(b, &got) != nil || len(got.Tasks) != 1 {
		t.Fatalf("the webhook answered %s: %s", resp.Status, b)
	}
	return got.Tasks[0]
}

// endOrStop waits for the task to end, and stops it at the limit.
func endOrStop(t *testing.T, pt *portal, db *store.Store, id domain.TaskID, limit time.Duration) (domain.Task, bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		got, err := db.Load(context.Background(), id)
		must(t, err)
		if got.State == domain.Done || got.State == domain.Failed || got.State == domain.Cancelled {
			return got, false
		}
		if time.Now().After(deadline) {
			pt.call(t, "POST", "/api/tasks/"+string(id)+"/stop", nil, nil)
			eventually(t, 2*time.Minute, "the stopped task ended", func() bool {
				got, err = db.Load(context.Background(), id)
				must(t, err)
				return got.State == domain.Cancelled || got.State == domain.Done || got.State == domain.Failed
			})
			return got, true
		}
		time.Sleep(2 * time.Second)
	}
}

// saveEvidence writes the task's snapshot, each published page, the Run page, the session's scrollback, the
// blocked requests, and the comments and calls the fake GitHub recorded.
func saveEvidence(t *testing.T, pt *portal, db *store.Store, fake *githubtest.Fake, id domain.TaskID, out, summary string) {
	t.Helper()
	if out == "" {
		return
	}
	save := func(name string, b []byte) { must(t, os.WriteFile(filepath.Join(out, name), b, 0o600)) }
	get := func(path string) []byte {
		req, err := http.NewRequest(http.MethodGet, "http://"+pt.addr+path, nil)
		must(t, err)
		req.Header.Set(userHeader, "Mia")
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return b
	}
	snapRaw := get("/api/tasks/" + string(id))
	save("snapshot.json", snapRaw)
	var snap snapshot
	_ = json.Unmarshal(snapRaw, &snap)
	for _, v := range snap.Versions {
		save(fmt.Sprintf("page-v%d.html", v.Version), get(strings.TrimPrefix(v.EntryURL, "http://"+pt.addr)))
		summary += fmt.Sprintf("version %d: %s\n", v.Version, v.Line)
	}
	save("run-page.html", get("/tasks/"+string(id)))
	save("transcript.txt", get("/api/tasks/"+string(id)+"/screen?lines=10000"))
	blocked, err := db.BlockedRequests(context.Background(), id)
	must(t, err)
	var bl strings.Builder
	for _, b := range blocked {
		fmt.Fprintf(&bl, "%s proxy: %s %s:%d%s rule=%q reason=%s detail=%q x%d\n", b.Proxy, b.Method, b.Host, b.Port, b.Path, b.Rule, b.Reason, b.Detail, b.Count)
	}
	save("blocked.txt", []byte(bl.String()))
	c, _ := json.MarshalIndent(fake.Comments(), "", "  ")
	save("comments.json", c)
	var calls strings.Builder
	for _, k := range fake.Calls() {
		fmt.Fprintf(&calls, "%s %s\n", k.Method, k.Path)
	}
	save("github-calls.txt", []byte(calls.String()))
	save("summary.txt", []byte(summary))
	t.Log(summary)
}
