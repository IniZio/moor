// Command proxy is a task's proxy, the Box egress proxy or the desk proxy. It reads its task's policy from
// the portal and listens on port 8080.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
)

const systemRoots = "/etc/ssl/certs/ca-certificates.crt"

func main() {
	if err := run(); err != nil {
		slog.Error("proxy", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := proxy.Config{
		Portal: os.Getenv("MOOR_PORTAL"), Task: os.Getenv("MOOR_TASK"), Token: os.Getenv("MOOR_TOKEN"), TaskToken: os.Getenv("MOOR_TASK_TOKEN"),
		Pass: os.Getenv("MOOR_PROXY_PASS"), Poll: time.Second, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	if cfg.Portal == "" || cfg.Task == "" || cfg.Token == "" || cfg.Pass == "" {
		return errors.New("MOOR_PORTAL, MOOR_TASK, MOOR_TOKEN and MOOR_PROXY_PASS are required")
	}
	ca, cert, err := proxy.NewCA(time.Now())
	if err != nil {
		return fmt.Errorf("proxy: %w", err)
	}
	if err := proxy.WriteTrust(orDefault(os.Getenv("MOOR_CA_DIR"), "/ca"), cert, systemRoots); err != nil {
		return fmt.Errorf("proxy: %w", err)
	}
	cfg.CA = ca
	from, err := redirectFrom(os.Getenv("MOOR_REDIRECT_FROM"))
	if err != nil {
		return err
	}
	cfg.Siblings = proxy.SiblingAddrs(from)
	cfg.Shadow = openShadow(cfg.Portal, cfg.Task)
	p := proxy.New(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go p.Run(ctx)
	select {
	case <-p.Ready():
	case <-ctx.Done():
		return nil
	}
	srv := &http.Server{Addr: ":8080", Handler: p, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	if err := serveRedirected(ctx, p, from, cfg.Log); err != nil {
		return err
	}
	cfg.Log.Info("proxy listening", "addr", srv.Addr, "task", cfg.Task)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// redirectFrom is the main Box's address, which only the Box proxy is given; the desk proxy's is the zero Addr.
func redirectFrom(from string) (netip.Addr, error) {
	if from == "" {
		return netip.Addr{}, nil
	}
	addr, err := netip.ParseAddr(from)
	if err != nil {
		return addr, fmt.Errorf("MOOR_REDIRECT_FROM: %w", err)
	}
	return addr, nil
}

// serveRedirected takes the TLS and HTTP connections the task's Boxes redirect from their nested containers, when addr
// is the main Box's address. The desk proxy gets none.
func serveRedirected(ctx context.Context, p *proxy.Proxy, addr netip.Addr, log *slog.Logger) error {
	if !addr.IsValid() {
		return nil
	}
	ln, err := net.Listen("tcp", ":8443")
	if err != nil {
		return fmt.Errorf("redirected tls: %w", err)
	}
	srv := &http.Server{Addr: ":8088", Handler: p.RedirectedHTTP(addr), ReadHeaderTimeout: 30 * time.Second}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		_ = srv.Close()
	}()
	go func() { log.Info("redirected tls", "err", p.ServeRedirectedTLS(ln, addr, 443)) }()
	go func() { log.Info("redirected http", "err", srv.ListenAndServe()) }()
	return nil
}

// openShadow opens the shadow forge of a task a Try measures: a clone of GitHub set to the stored copy the portal keeps,
// in a folder of its own, with its pull requests linked to the task's page on the portal.
func openShadow(portal, task string) proxy.OpenShadow {
	return func(ctx context.Context, repo string, token func(context.Context) (string, error), store proxy.CopyStore) (proxy.Shadow, error) {
		dir, err := os.MkdirTemp("", "moor-shadow-")
		if err != nil {
			return nil, fmt.Errorf("the shadow of %s: %w", repo, err)
		}
		sh, err := shadowforge.Open(ctx, shadowforge.Seed{
			Dir: dir, Repo: repo, Git: "https://github.com", API: "https://api.github.com",
			Page: portal + "/tasks/" + task + "/shadow", Token: token, Store: store, PullRequests: domain.AccessWrite,
		})
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, err //nolint:wrapcheck // the shadow names the repository
		}
		return sh, nil
	}
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
