package proxy_test

import (
	"bufio"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/proxy"
)

// connectRaw opens a CONNECT to target through the rig's proxy and returns the connection after the proxy's answer.
func connectRaw(t *testing.T, g *rig, target string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	u, _ := url.Parse(g.proxy)
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	auth := base64.StdEncoding.EncodeToString([]byte("x:" + pass))
	_, _ = io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\nProxy-Authorization: Basic "+auth+"\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	return c, br, resp.StatusCode
}

func TestASiblingTunnelStillAnswersAfterTheClientHalfCloses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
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
				b, _ := io.ReadAll(c)
				_, _ = io.WriteString(c, "pong:"+string(b))
			}()
		}
	}()
	g := newRig(t, policy(1), siblingsOf(map[string][]string{"api": {"10.251.77.11"}}))
	proxy.ForgeAt(g.p, ln.Addr().String())
	c, br, code := connectRaw(t, g, "api:3000")
	if code != http.StatusOK {
		t.Fatalf("CONNECT to a sibling: %d", code)
	}
	_, _ = io.WriteString(c, "ping")
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if got, err := io.ReadAll(br); string(got) != "pong:ping" {
		t.Fatalf("after a half-close the sibling's answer read %q (%v), want pong:ping", got, err)
	}
}

func TestARefusedHTTPSTunnelWhoseClientSendsNothingIsClosedAndReportedOnce(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.Handshake = 200 * time.Millisecond })
	c, br, code := connectRaw(t, g, "unlisted.example:443")
	if code != http.StatusOK {
		t.Fatalf("a refused tunnel on 443: %d", code)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("a silent refused tunnel read %v, want the proxy to close it once its handshake time passed", err)
	}
	tunnelReported(t, g, "unlisted.example")
}
