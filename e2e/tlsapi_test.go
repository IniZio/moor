package e2e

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
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// fakeAPIOverTLS serves api over TLS as api.github.com on the bridge's gateway, under a CA it makes, and returns
// that CA and the address. Its certificate also names the hosts in also.
func fakeAPIOverTLS(t *testing.T, api http.Handler, also ...string) ([]byte, string) {
	t.Helper()
	caPEM, cert := rigCert(t, append([]string{"api.github.com"}, also...), nil)
	gw := strings.TrimSpace(mustRun(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	must(t, err)
	srv := &http.Server{
		Handler: api, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return caPEM, ln.Addr().String()
}

// rigCert makes a test CA and gives its PEM and a server certificate it signed for the names and addresses.
func rigCert(t *testing.T, names []string, ips []net.IP) ([]byte, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	caTpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "evidence rig CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	must(t, err)
	ca, err := x509.ParseCertificate(caDER)
	must(t, err)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, IPAddresses: ips,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, ca, &leafKey.PublicKey, caKey)
	must(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}

// trustingProxy builds the proxy image with the rig's CA among its roots, so it verifies the fake API.
func trustingProxy(t *testing.T, dir, prefix string, caPEM []byte) string {
	t.Helper()
	ctx := filepath.Join(dir, "proxyimg")
	must(t, os.MkdirAll(ctx, 0o755))
	must(t, os.WriteFile(filepath.Join(ctx, "rig-ca.pem"), caPEM, 0o644))
	df := "FROM " + image("proxy") + "\nUSER 0\nCOPY rig-ca.pem /tmp/rig-ca.pem\nRUN cat /tmp/rig-ca.pem >> /etc/ssl/certs/ca-certificates.crt && rm /tmp/rig-ca.pem\nUSER 65534\n"
	must(t, os.WriteFile(filepath.Join(ctx, "Dockerfile"), []byte(df), 0o644))
	name := prefix + "-proxy:rig"
	mustRun(t, "docker", "build", "-q", "-t", name, ctx)
	t.Cleanup(func() { _, _ = runCmd("docker", "rmi", "-f", name) })
	return name
}

// apiAlias starts the forwarder and joins it to the task's egress network as api.github.com, and the hosts in also,
// once the runner made it.
func apiAlias(t *testing.T, dir, prefix string, id domain.TaskID, apiAddr string, also ...string) string {
	t.Helper()
	bin := dir + "/tcpfwd"
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/tcpfwd")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the forwarder: %v: %s", err, o)
	}
	name := prefix + "-ghapi"
	mustRun(t, "docker", "run", "-d", "--name", name, "--network", "none", "-e", "LISTEN=:443", "-e", "TARGET="+apiAddr,
		"-v", bin+":/tcpfwd:ro", "alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f", "/tcpfwd")
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", name) })
	egress := prefix + "-" + string(id) + "-egress"
	eventually(t, 5*time.Minute, "the egress network", func() bool {
		_, err := runCmd("docker", "network", "inspect", egress)
		return err == nil
	})
	mustRun(t, "docker", "network", "disconnect", "none", name)
	args := []string{"network", "connect", "--alias", "api.github.com"}
	for _, h := range also {
		args = append(args, "--alias", h)
	}
	mustRun(t, "docker", append(args, egress, name)...)
	return name
}
