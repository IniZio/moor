package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/wire"
)

// fakeDaemon answers the docker CLI as a daemon whose task t1 has every part but its Box exited.
type fakeDaemon struct {
	mu     sync.Mutex
	starts int
	ln     *net.UnixListener
	prefix string
	parts  []daemonPart
	start  func(http.ResponseWriter)
}

type daemonPart struct{ id, name, part string }

func serveDaemon(t *testing.T, sock, prefix string, start func(http.ResponseWriter)) *fakeDaemon {
	t.Helper()
	fd := &fakeDaemon{prefix: prefix, start: start}
	for i, p := range deskPartNames {
		fd.parts = append(fd.parts, daemonPart{fmt.Sprintf("%02d%062x", i+1, 0), prefix + "-t1-" + p, p})
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	fd.ln = ln
	srv := &http.Server{Handler: http.HandlerFunc(fd.serve), ReadHeaderTimeout: time.Minute}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return fd
}

func (fd *fakeDaemon) serve(w http.ResponseWriter, r *http.Request) {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	last, owner := segs[len(segs)-1], ""
	if len(segs) > 1 {
		owner = segs[len(segs)-2]
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case last == "_ping":
		w.Header().Set("Api-Version", "1.47")
		_, _ = w.Write([]byte("OK"))
	case last == "networks":
		_, _ = w.Write([]byte("[]"))
	case last == "json" && owner == "containers":
		var out []map[string]any
		for _, p := range fd.parts {
			out = append(out, map[string]any{"Id": p.id, "Names": []string{"/" + p.name}, "State": "exited", "Labels": fd.labels(p)})
		}
		_ = json.NewEncoder(w).Encode(out)
	case last == "json":
		fd.inspect(w, owner)
	case last == "start" && r.Method == http.MethodPost:
		fd.mu.Lock()
		fd.starts++
		fd.mu.Unlock()
		fd.start(w)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"the fake daemon has no ` + r.URL.Path + `"}`))
	}
}

func (fd *fakeDaemon) labels(p daemonPart) map[string]string {
	return map[string]string{"moor.product": fd.prefix, "moor.task": "t1", "moor.run": "1", "moor.gen": "1", "moor.part": p.part}
}

func (fd *fakeDaemon) inspect(w http.ResponseWriter, ref string) {
	i := slices.IndexFunc(fd.parts, func(p daemonPart) bool { return strings.HasPrefix(p.id, ref) || p.name == ref })
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
		return
	}
	p := fd.parts[i]
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Id": p.id, "Name": "/" + p.name, "Config": map[string]any{"Labels": fd.labels(p)},
		"State": map[string]any{"Status": "exited", "Running": false, "ExitCode": 137},
	})
}

func (fd *fakeDaemon) down(t *testing.T, sockGone bool) {
	t.Helper()
	fd.ln.SetUnlinkOnClose(sockGone)
	if err := fd.ln.Close(); err != nil {
		t.Fatal(err)
	}
}

func (fd *fakeDaemon) startsSeen() int {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	return fd.starts
}

func cutShort(w http.ResponseWriter) {
	c, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = c.Close()
	}
}

func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "docker.sock")
}

func reviveOnDaemon(t *testing.T, sock string) func() error {
	t.Helper()
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	d, err := docker.New(docker.Config{Prefix: "moorna"})
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t)
	s, stop := g.start(host{d}, g.desks.connect)
	t.Cleanup(stop)
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &wire.TaskListReply{}); err != nil {
		t.Fatalf("the runner serves no list: %v", err)
	}
	return func() error { return call(g.ctx, s, wire.KindTaskStart, revived(startMsg("t1", 1, 1)), nil) }
}

// A revive whose Docker does not answer, as one shutting down, is answered busy and tried afresh when sent again.
func TestAReviveWhoseDockerDoesNotAnswerIsAnsweredBusyAndTriedAfresh(t *testing.T) {
	sock := shortSock(t)
	fd := serveDaemon(t, sock, "moorna", cutShort)
	revive := reviveOnDaemon(t, sock)
	for i := range 2 {
		if err := revive(); !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
			t.Fatalf("revive %d answered %v, want busy", i+1, err)
		}
	}
	if n := fd.startsSeen(); n != 2 {
		t.Errorf("the daemon was asked %d docker starts, want one per revive", n)
	}
}

// A revive whose Docker stopped answering after the runner linked, its socket left refusing or gone, is answered busy.
func TestAReviveWhoseDockerStoppedIsAnsweredBusy(t *testing.T) {
	for _, c := range []struct {
		name     string
		sockGone bool
	}{{"the socket refused", false}, {"the socket gone", true}} {
		t.Run(c.name, func(t *testing.T) {
			sock := shortSock(t)
			fd := serveDaemon(t, sock, "moorna", cutShort)
			revive := reviveOnDaemon(t, sock)
			fd.down(t, c.sockGone)
			if err := revive(); !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
				t.Fatalf("revive answered %v, want busy", err)
			}
		})
	}
}

// A start Docker refuses for the container itself fails the revive as before.
func TestAReviveWhoseContainerDockerRefusesToStartIsNotBusy(t *testing.T) {
	sock := shortSock(t)
	serveDaemon(t, sock, "moorna", func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"container is marked for removal and cannot be started"}`))
	})
	revive := reviveOnDaemon(t, sock)
	err := revive()
	if err == nil || errors.Is(err, &wire.Error{Code: wire.CodeBusy}) || !strings.Contains(err.Error(), "container is marked for removal and cannot be started") {
		t.Fatalf("revive answered %v, want it refused with Docker's reason", err)
	}
}
