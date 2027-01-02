package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeVsock(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	return fakeVsockOn(t, dockerPort, serve)
}

// fakeVsockOn stands in for cloud-hypervisor's hybrid vsock socket: it answers CONNECT to port and hands the
// stream to serve, and refuses any other port as cloud-hypervisor does, by closing.
func fakeVsockOn(t *testing.T, port int, serve func(net.Conn)) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "vsock.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				line, _ := r.ReadString('\n')
				if line != fmt.Sprintf("CONNECT %d\n", port) {
					return
				}
				_, _ = io.WriteString(c, "OK 1073741824\n")
				serve(c)
			}()
		}
	}()
	return sock
}

func startRelay(t *testing.T, sock string, port int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go relay(ln, sock, port, io.Discard)
	return ln.Addr().String()
}

func TestRelayCarriesBothWaysAndHalfCloses(t *testing.T) {
	t.Parallel()
	sock := fakeVsock(t, func(c net.Conn) {
		b, _ := io.ReadAll(c)
		_, _ = c.Write([]byte(strings.ToUpper(string(b))))
	})
	c, err := net.Dial("tcp", startRelay(t, sock, 2375))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_, _ = io.WriteString(c, "hello guest")
	_ = c.(*net.TCPConn).CloseWrite()
	got, _ := io.ReadAll(c)
	if string(got) != "HELLO GUEST" {
		t.Fatalf("got %q through the relay", got)
	}
}

func TestRelayClosesWhenTheGuestRefuses(t *testing.T) {
	t.Parallel()
	sock := fakeVsock(t, func(net.Conn) {})
	c, err := net.Dial("tcp", startRelay(t, sock, 9999))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if n, err := c.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read %d, %v: want the relay to close", n, err)
	}
}

func TestReadyAnswersOnlyWhenDockerPings(t *testing.T) {
	t.Parallel()
	sock := fakeVsock(t, func(c net.Conn) {
		req, err := http.ReadRequest(bufio.NewReader(c))
		if err != nil || req.URL.Path != "/_ping" {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nOK")
	})
	if err := ready(startRelay(t, sock, 2375), 2*time.Second); err != nil {
		t.Fatalf("ready with a dockerd behind the relay: %v", err)
	}
	down := startRelay(t, filepath.Join(t.TempDir(), "absent.sock"), 2375)
	if err := ready(down, 2*time.Second); err == nil {
		t.Fatal("ready with no VM: want an error")
	}
}

// fakeAPI stands in for cloud-hypervisor's API socket; onPower runs when the power button is pressed.
func fakeAPI(t *testing.T, onPower func()) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "ch.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v1/vm.power-button" {
			http.NotFound(w, r)
			return
		}
		onPower()
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestStopWaitsForTheGuestToPowerOff(t *testing.T) {
	t.Parallel()
	done := make(chan error, 1)
	api := fakeAPI(t, func() { done <- nil })
	killed := false
	err := stop(api, done, 10*time.Second, func() error { killed = true; return nil }, io.Discard)
	if err != nil || killed {
		t.Fatalf("stop: %v, killed %v: want a clean power off", err, killed)
	}
}

func TestStopKillsAGuestThatIgnoresThePowerButton(t *testing.T) {
	t.Parallel()
	done := make(chan error, 1)
	pressed := make(chan struct{}, 1)
	api := fakeAPI(t, func() { pressed <- struct{}{} })
	err := stop(api, done, 100*time.Millisecond, func() error { done <- errors.New("killed"); return nil }, io.Discard)
	if err == nil {
		t.Fatal("stop: want an error for a killed guest")
	}
	select {
	case <-pressed:
	default:
		t.Fatal("power button never pressed")
	}
}
