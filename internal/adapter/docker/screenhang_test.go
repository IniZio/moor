package docker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// TestBoxScreenSilentX11vnc opens a screen whose x11vnc the agent replaced with one that never speaks: the viewer gets
// ErrNoScreen within helloWait, nothing of it stays in the Box or on the host, and a caller that gives up first is let go.
func TestBoxScreenSilentX11vnc(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "mute", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	b := screenBox{d: d, key: key, box: d.name(key.Task, string(Box))}
	start := time.Now()
	healthy := b.open(t, context.Background(), false)
	t.Logf("a healthy viewer read its hello in %s", time.Since(start))
	_ = healthy.Close()
	viewersLeft(t, b.box, 0)

	const standIn = "/usr/local/bin/x11vnc"
	sh(t, "docker", "exec", "-u", "0", b.box, "sh", "-c", "printf '#!/bin/sh\\nread -r _\\n' >"+standIn+" && chmod +x "+standIn)
	start = time.Now()
	answer := make(chan error, 1)
	go func() { _, err := d.Screen(context.Background(), key.Task, domain.MainBox, false); answer <- err }()
	want := "x11vnc sent nothing in " + strconv.Itoa(int(helloWait/time.Second)) + " seconds"
	select {
	case err := <-answer:
		if !errors.Is(err, ErrNoScreen) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("a silent x11vnc answered %v after %s, want ErrNoScreen ending %q", err, time.Since(start), want)
		}
	case <-time.After(helloWait + 5*time.Second):
		t.Fatalf("a silent x11vnc left the viewer waiting past %s", helloWait+5*time.Second)
	}
	silentLeftNothing(t, b.box)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start = time.Now()
	if _, err := d.Screen(ctx, key.Task, domain.MainBox, false); err == nil || time.Since(start) > helloWait/2 {
		t.Errorf("a caller that left after a second waited %s and got %v, want an error soon after it left", time.Since(start), err)
	}
	silentLeftNothing(t, b.box)

	sh(t, "docker", "exec", "-u", "0", b.box, "rm", standIn)
	_ = b.open(t, context.Background(), true)
}

// silentLeftNothing fails on any viewer's process in the Box or docker exec of the test's own still running for box.
func silentLeftNothing(t *testing.T, box string) {
	t.Helper()
	viewersLeft(t, box, 0)
	if out, err := exec.Command("pgrep", "-a", "-P", strconv.Itoa(os.Getpid()), "-f", "docker exec -i "+box+" ").Output(); err == nil {
		t.Errorf("docker exec children of the test still run: %s", out)
	}
}
