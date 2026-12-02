package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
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
