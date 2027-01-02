package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	return ln, nil
}

// relay carries each connection to port in the guest, through cloud-hypervisor's hybrid vsock socket.
func relay(ln net.Listener, vsock string, port int, log io.Writer) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			g, err := dialVsock(vsock, port)
			if err != nil {
				_, _ = fmt.Fprintln(log, "moor-vmhost:", err)
				_ = c.Close()
				return
			}
			splice(c, g)
		}()
	}
}

// dialVsock does the hybrid vsock handshake: "CONNECT <port>\n", answered by "OK <host port>\n". It reads the answer
// a byte at a time so no byte of the stream after it is lost.
func dialVsock(sock string, port int) (net.Conn, error) {
	return dialVsockBy(sock, port, time.Now().Add(10*time.Second))
}

func dialVsockBy(sock string, port int, by time.Time) (net.Conn, error) {
	g, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("vsock: %w", err)
	}
	_ = g.SetDeadline(by)
	line, err := handshake(g, port)
	if err == nil && !strings.HasPrefix(line, "OK") {
		err = fmt.Errorf("refused: %q", line)
	}
	if err != nil {
		_ = g.Close()
		return nil, fmt.Errorf("vsock handshake to port %d: %w", port, err)
	}
	_ = g.SetDeadline(time.Time{})
	return g, nil
}

func handshake(g net.Conn, port int) (string, error) {
	if _, err := fmt.Fprintf(g, "CONNECT %d\n", port); err != nil {
		return "", fmt.Errorf("write: %w", err)
	}
	var line []byte
	b := make([]byte, 1)
	for len(line) < 128 {
		if _, err := g.Read(b); err != nil {
			return string(line), fmt.Errorf("read: %w", err)
		}
		if b[0] == '\n' {
			return string(line), nil
		}
		line = append(line, b[0])
	}
	return string(line), errors.New("answer too long")
}

type halfCloser interface{ CloseWrite() error }

func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if h, ok := dst.(halfCloser); ok {
			_ = h.CloseWrite()
		}
		done <- struct{}{}
	}
	go pipe(a, b)
	go pipe(b, a)
	<-done
	<-done
	_ = a.Close()
	_ = b.Close()
}

// ready succeeds when the guest's dockerd answers a ping through the relay.
func ready(addr string, timeout time.Duration) error {
	c := http.Client{Timeout: timeout}
	resp, err := c.Get("http://" + addr + "/_ping")
	if err != nil {
		return fmt.Errorf("docker ping: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	if resp.StatusCode != http.StatusOK || string(b) != "OK" {
		return fmt.Errorf("docker ping: %s %q", resp.Status, b)
	}
	return nil
}
