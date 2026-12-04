package docker

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// alpineImage runs the forwarder that stands in for an upstream on a task's egress network.
const alpineImage = "alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f"

// fakeUpstream is an HTTPS server on the Docker bridge's gateway that answers for names under a CA of its own, and
// records the host and path of each request it serves.
type fakeUpstream struct {
	ca    []byte
	addr  string
	mu    sync.Mutex
	calls []string
}

func (f *fakeUpstream) count(hostPath string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == hostPath {
			n++
		}
	}
	return n
}

func (f *fakeUpstream) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// serveUpstream starts h over TLS on the gateway, with a certificate for names signed by a CA it makes.
func serveUpstream(t *testing.T, h http.Handler, names ...string) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{}
	var cert tls.Certificate
	f.ca, cert = upstreamCert(t, names)
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	f.addr = ln.Addr().String()
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = r.Host
			}
			f.mu.Lock()
			f.calls = append(f.calls, host+" "+r.URL.Path)
			f.mu.Unlock()
			h.ServeHTTP(w, r)
		}),
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return f
}

// upstreamCert makes a CA and gives its PEM and a server certificate it signed for names.
func upstreamCert(t *testing.T, names []string) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake upstream CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}

// trustingProxy builds the proxy image with caPEM among its roots, so the proxy verifies the fake upstream.
func trustingProxy(t *testing.T, prefix string, caPEM []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "upstream-ca.pem"), caPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	df := "FROM " + image("proxy") + "\nUSER 0\nCOPY upstream-ca.pem /tmp/upstream-ca.pem\n" +
		"RUN cat /tmp/upstream-ca.pem >> /etc/ssl/certs/ca-certificates.crt && rm /tmp/upstream-ca.pem\nUSER 65534\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o644); err != nil {
		t.Fatal(err)
	}
	name := prefix + "-proxy:upstream"
	sh(t, "docker", "build", "-q", "-t", name, dir)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", "-f", name).CombinedOutput() })
	return name
}

// upstreamAlias starts a forwarder to f on the task's egress network under names, so the egress proxy reaches f when
// it resolves them. It gives the forwarder's name, which must go before the task's network does.
func upstreamAlias(t *testing.T, d *Docker, task domain.TaskID, f *fakeUpstream, names ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tcpfwd")
	cmd := exec.Command("go", "build", "-o", bin, "../../../e2e/testdata/tcpfwd")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the forwarder: %v: %s", err, out)
	}
	name := d.name(task, "upstream")
	sh(t, "docker", "run", "-d", "--name", name, "--network", "none", "-e", "LISTEN=:443", "-e", "TARGET="+f.addr,
		"-v", bin+":/tcpfwd:ro", alpineImage, "/tcpfwd")
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", name).CombinedOutput() })
	sh(t, "docker", "network", "disconnect", "none", name)
	args := []string{"network", "connect"}
	for _, n := range names {
		args = append(args, "--alias", n)
	}
	sh(t, "docker", append(args, d.name(task, netEgress), name)...)
	return name
}
