package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestTrimGuestReadsFstrimsAnswer(t *testing.T) {
	t.Parallel()
	for answer, ok := range map[string]bool{"trimmed\n": true, "fstrim: /: Operation not supported\n": false, "": false} {
		sock := fakeVsockOn(t, trimPort, func(c net.Conn) { _, _ = io.WriteString(c, answer) })
		if err := trimGuest(sock); (err == nil) != ok {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
}

func TestTrimLoopKeepsGoingAndSaysEachFailureOnce(t *testing.T) {
	t.Parallel()
	passes := make(chan struct{})
	sock := fakeVsockOn(t, trimPort, func(c net.Conn) {
		_, _ = io.WriteString(c, "no discard\n")
		passes <- struct{}{}
	})
	ctx, cancel := context.WithCancel(context.Background())
	var log bytes.Buffer
	ended := make(chan struct{})
	go func() {
		trimLoop(ctx, sock, t.TempDir()+"/absent", time.Millisecond, time.Millisecond, &log)
		close(ended)
	}()
	for range 3 {
		select {
		case <-passes:
		case <-time.After(5 * time.Second):
			t.Fatal("no further pass after a failed one")
		}
	}
	cancel()
	go func() {
		for range passes {
		}
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop outlived its context")
	}
	for _, layer := range []string{"trim the guest", "trim the claim"} {
		if n := strings.Count(log.String(), layer); n != 1 {
			t.Errorf("%q said %d times in\n%s", layer, n, log.String())
		}
	}
}
