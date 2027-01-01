package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/wire"
)

func TestARealTaskInAHeldBoxWorksInItsBoxAndItsStopLeavesTheBoxAndItsWork(t *testing.T) {
	h, prefix := realHost(t)
	t.Cleanup(func() { _ = h.d.Down(context.Background(), docker.Key{Task: "box-7", Run: 1 << 40, Gen: 1 << 40}) })
	g := rigWithin(t, 5*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	m := wire.BoxMake{Fence: wire.Fence{Task: "box-7", Run: 1, Gen: 1}, Proxies: h.start.Proxies, Images: h.start.Images}
	if err := call(g.ctx, s, wire.KindBoxMake, m, &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	start := h.start
	start.LazyBox, start.Repo, start.In = true, wire.Repo{}, &m.Fence
	if err := call(g.ctx, s, wire.KindTaskStart, start, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	desk, box := prefix+"-t1-desk", prefix+"-box-7-box"
	out, err := exec.Command("docker", "exec", desk, "bash.real", "-c", `export BOX_SSH=$HARNESS_BOX_SSH; exec bash -c "$0"`,
		"echo from-the-desk > /workspace/note.txt && hostname").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != box {
		t.Fatalf("a command from the desk ran with %v and said %q, want it run in %s", err, out, box)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	if left := dockerLines(t, "ps", "-a", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.task=t1"); len(left) != 0 {
		t.Fatalf("t1's stop left containers %v", left)
	}
	if n := len(running(t, prefix)); n != len(heldPartNames) {
		t.Fatalf("%d containers run after t1's stop, want the held Box's %d", n, len(heldPartNames))
	}
	got, err := exec.Command("docker", "exec", "-u", docker.DefaultBoxUID, box, "cat", "/workspace/note.txt").CombinedOutput()
	if err != nil || string(got) != "from-the-desk\n" {
		t.Fatalf("after t1's stop the Box gave %v: %q, want the file the task wrote", err, got)
	}
}

func TestARealSecondTaskInAHeldBoxFindsNoSessionIdNorPageTheFirstLeftInItsShare(t *testing.T) {
	h, prefix := realHost(t)
	t.Cleanup(func() { _ = h.d.Down(context.Background(), docker.Key{Task: "box-7", Run: 1 << 40, Gen: 1 << 40}) })
	g := rigWithin(t, 5*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	m := wire.BoxMake{Fence: wire.Fence{Task: "box-7", Run: 1, Gen: 1}, Proxies: h.start.Proxies, Images: h.start.Images}
	if err := call(g.ctx, s, wire.KindBoxMake, m, &wire.BoxMakeReply{}); err != nil {
		t.Fatal(err)
	}
	first := h.start
	first.LazyBox, first.Repo, first.In = true, wire.Repo{}, &m.Fence
	if err := call(g.ctx, s, wire.KindTaskStart, first, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	left := "mkdir -p /share/claude /share/publish/req.1 /share/box/main && echo ca3da7eb > /share/claude/session && " +
		"echo page > /share/publish/req.1/index.html && echo run > /share/box/main/1.cmd"
	if out, err := exec.Command("docker", "exec", prefix+"-t1-desk", "sh", "-c", left).CombinedOutput(); err != nil {
		t.Fatalf("t1's desk wrote its share with %v: %s", err, out)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: first.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	second := first
	second.Fence = wire.Fence{Task: "t2", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = h.d.Down(context.Background(), docker.Key{Task: "t2", Run: 1 << 40, Gen: 1 << 40}) })
	if err := call(g.ctx, s, wire.KindTaskStart, second, &wire.TaskStartReply{}); err != nil {
		t.Fatal(err)
	}
	look := "for f in /share/claude/session /share/publish/req.1/index.html /share/box/main/1.cmd; do [ -e $f ] && echo $f; done; true"
	out, err := exec.Command("docker", "exec", prefix+"-t2-desk", "sh", "-c", look).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "/share/box/main/1.cmd" {
		t.Fatalf("t2's desk found %q (%v) of what t1 left, want only the Box's command record", out, err)
	}
}
