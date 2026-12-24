package proxy_test

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// proposeOwn is the last of the four lines for a task whose policy names no saved spec.
const proposeOwn = "Propose that line as a change to this task's stored prompt with the propose tool: call it with no arguments to read the stored prompt, " +
	"then again with why, target task_spec and edits that set that line's key to its whole new value. List every refusal in this task: the refused tool\n"

func TestARefusedHTTPSTunnelFinishesTLSAndAnswersEachRequestWithTheFourLines(t *testing.T) {
	g := newRig(t, policy(1))
	resp, body := do(t, g.client, "GET", "https://unlisted.example/a?q=1", nil)
	want := "moor refused GET https://unlisted.example/a\n" +
		"host unlisted.example: no task, repository or org rule allows GET /a on it\n" +
		"Narrowest line: permissions.hosts: [unlisted.example]\n" + proposeOwn
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "host_not_allowed" || body != want {
		t.Fatalf("a tunnel to an unlisted host on 443: %s, reason %q:\n%s\nwant the four lines:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	time.Sleep(100 * time.Millisecond)
	got := g.portal.reports()
	if r := (wire.BlockedReport{Task: "7", Host: "unlisted.example", Port: 443, Method: "GET", Path: "/a", Entry: "GET /a", Reason: "host_not_allowed"}); len(got) != 1 || got[0] != r {
		t.Fatalf("reports %+v, want only %+v", got, r)
	}
}

// tunnelReported is the one report of a refused tunnel to host on 443 that carried no request.
func tunnelReported(t *testing.T, g *rig, host string) {
	t.Helper()
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	time.Sleep(100 * time.Millisecond)
	got := g.portal.reports()
	if r := (wire.BlockedReport{Task: "7", Host: host, Port: 443, Method: "CONNECT", Entry: "*", Reason: "host_not_allowed"}); len(got) != 1 || got[0] != r {
		t.Fatalf("reports %+v, want only %+v", got, r)
	}
}

func TestARefusedHTTPSTunnelWhoseClientRejectsTheCertificateIsReportedOnce(t *testing.T) {
	g := newRig(t, policy(1))
	tr := g.client.Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: x509.NewCertPool()}
	if resp, err := (&http.Client{Timeout: 5 * time.Second, Transport: tr}).Get("https://unlisted.example/a"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a client that trusts no proxy certificate completed TLS")
	}
	tunnelReported(t, g, "unlisted.example")
}

func TestARedirectedTLSClientThatRejectsTheCertificateIsReportedOnce(t *testing.T) {
	g := newRig(t, policy(1))
	if c, err := tls.Dial("tcp", redirectedTLS(t, g, loopback, 443), &tls.Config{ServerName: "unlisted.test", RootCAs: x509.NewCertPool()}); err == nil {
		_ = c.Close()
		t.Fatal("a client that trusts no proxy certificate completed TLS")
	}
	tunnelReported(t, g, "unlisted.test")
}

func TestARefusedHTTPSTunnelThatCarriedARequestIsReportedOnceByItsRequest(t *testing.T) {
	g := newRig(t, policy(1))
	if resp, _ := do(t, g.client, "GET", "https://unlisted.example/a", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a tunnel to an unlisted host on 443: %s", resp.Status)
	}
	g.client.CloseIdleConnections()
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	got := g.portal.reports()
	if r := (wire.BlockedReport{Task: "7", Host: "unlisted.example", Port: 443, Method: "GET", Path: "/a", Entry: "GET /a", Reason: "host_not_allowed"}); len(got) != 1 || got[0] != r {
		t.Fatalf("reports %+v, want only %+v", got, r)
	}
}
