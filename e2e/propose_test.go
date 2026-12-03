package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type proposal struct {
	Key, Kind, Text string
	Files           []struct{ Path, Text string }
}

// proposalPortal is the portal's ask route for task 7, which answers each proposal with its branch and page.
func proposalPortal(t *testing.T) (string, func() []proposal) {
	t.Helper()
	var mu sync.Mutex
	var got []proposal
	ln, err := net.Listen("tcp", gatewayAddr(t))
	must(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p proposal
		if r.URL.Path != "/internal/tasks/7/asks" || r.Header.Get("Authorization") != "Bearer task-token" || json.NewDecoder(r.Body).Decode(&p) != nil {
			http.Error(w, "not the ask route", http.StatusBadRequest)
			return
		}
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"kind": p.Kind, "branch": "moor/task-7-" + p.Key[:8], "change": "https://github.com/example-org/team-home/pull/3"})
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String(), func() []proposal { mu.Lock(); defer mu.Unlock(); return append([]proposal(nil), got...) }
}

func TestTheProposeToolSendsTheFolderAsHomeFilesUnderOneKeyAndDoesNotWait(t *testing.T) {
	dockerTest(t)
	portal, got := proposalPortal(t)
	dir := t.TempDir()
	note := filepath.Join(dir, "repos", "github.com", "example-org", "shop-web", "seed-data", "SKILL.md")
	must(t, os.MkdirAll(filepath.Dir(note), 0o755))
	must(t, os.WriteFile(note, []byte("- Teacher login t1. <!-- from: task/7, kind: repo -->\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644))
	must(t, filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error { must(t, err); return os.Chmod(p, 0o755) }))
	run := func() string {
		return mustRun(t, "docker", "run", "--rm", "--entrypoint", "/usr/local/bin/propose", "-e", "MOOR_PORTAL="+portal, "-e", "MOOR_TASK=7",
			"-e", "MOOR_TASK_TOKEN=task-token", "-v", dir+":/change:ro", image("desk"), "Note the seed login\n\nTasks keep asking for it.", "/change")
	}
	out := run()
	if !strings.Contains(out, "Proposed https://github.com/example-org/team-home/pull/3 on branch moor/task-7-") {
		t.Fatalf("propose printed %q", out)
	}
	run()
	sent := got()
	if len(sent) != 2 || sent[0].Key != sent[1].Key || sent[0].Kind != "propose" || !strings.HasPrefix(sent[0].Text, "Note the seed login") {
		t.Fatalf("sent %+v, want the same proposal twice under one key", sent)
	}
	if f := sent[0].Files; len(f) != 2 || f[0].Path != "README" || f[1].Path != "repos/github.com/example-org/shop-web/seed-data/SKILL.md" || !strings.Contains(f[1].Text, "kind: repo") {
		t.Fatalf("files %+v, want each with its path from the folder's root", f)
	}
}

// specPortal is the portal's repo spec route for task 7, which holds v3, and its ask route, which keeps each proposal.
func specPortal(t *testing.T) (string, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var got []map[string]any
	ln, err := net.Listen("tcp", gatewayAddr(t))
	must(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer task-token" {
			http.Error(w, "not the task's token", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/tasks/7/repo-spec":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 3, "text": "hosts:\n  - download.redis.io\n"})
		case r.Method == http.MethodPost && r.URL.Path == "/internal/tasks/7/asks":
			var p map[string]any
			if json.NewDecoder(r.Body).Decode(&p) != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			mu.Lock()
			got = append(got, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "kind": "propose", "repo_spec": map[string]any{"base": 3, "text": p["repo_spec"]}})
		default:
			http.Error(w, "no such route", http.StatusNotFound)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String(), func() []map[string]any { mu.Lock(); defer mu.Unlock(); return append([]map[string]any(nil), got...) }
}

func TestTheProposeToolPrintsTheRepoSpecAndProposesAWholeNewOneWithoutWaiting(t *testing.T) {
	dockerTest(t)
	portal, got := specPortal(t)
	dir := t.TempDir()
	spec := "hosts:\n  - download.redis.io\n  - fonts.example.com\n"
	must(t, os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(spec), 0o644))
	must(t, os.Chmod(dir, 0o755))
	base := []string{
		"run", "--rm", "--entrypoint", "/usr/local/bin/propose", "-e", "MOOR_PORTAL=" + portal, "-e", "MOOR_TASK=7",
		"-e", "MOOR_TASK_TOKEN=task-token", "-v", dir + ":/change:ro", image("desk"),
	}
	run := func(args ...string) string { return mustRun(t, "docker", append(base, args...)...) }
	if out := run("--repo-spec"); !strings.Contains(out, "v3") || !strings.Contains(out, "hosts:\n  - download.redis.io\n") {
		t.Fatalf("propose --repo-spec printed %q, want v3 and its text", out)
	}
	// The hint goes to stderr, so a spec printed into a file holds only the spec.
	if stdout, err := exec.Command("docker", append(base, "--repo-spec")...).Output(); err != nil || !strings.HasPrefix(string(stdout), "hosts:") {
		t.Fatalf("propose --repo-spec stdout %q, %v: want the spec alone", stdout, err)
	}
	out := run("--repo-spec", "Allow fonts.example.com\n\nThe build fetches its fonts there and got a 403.", "/change/spec.yaml")
	if !strings.Contains(out, "Proposed a repository spec change over v3") {
		t.Fatalf("propose printed %q", out)
	}
	run("--repo-spec", "Allow fonts.example.com\n\nThe build fetches its fonts there and got a 403.", "/change/spec.yaml")
	sent := got()
	if len(sent) != 2 || sent[0]["key"] != sent[1]["key"] || sent[0]["kind"] != "propose" || sent[0]["repo_spec"] != spec ||
		!strings.HasPrefix(sent[0]["text"].(string), "Allow fonts.example.com") || sent[0]["files"] != nil {
		t.Fatalf("sent %+v, want the same repo spec proposal twice under one key", sent)
	}
}
