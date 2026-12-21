// Command portal serves the product: pages, webhooks, the product MCP and runner links.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // a schedule's time zone is read where the image has no zone files

	"github.com/IniZio/moor/internal/web"
)

var version = "dev"

// answerWindow is how long a call that answered as the stop began has to send its answer before every stream ends.
const answerWindow = time.Second

// shutdownGrace is the longest the portal drains after SIGTERM, which the stop rule bounds at 30 seconds.
const shutdownGrace = 30 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "portal:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string) error {
	cfg, err := parseConfig(args, getenv)
	if err != nil {
		return err
	}
	handler, closeApp, err := build(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeApp()
	ln, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return serve(ctx, ln, handler, shutdownGrace)
}

// serve answers on ln until ctx ends, then drains for at most grace.
func serve(ctx context.Context, ln net.Listener, handler http.Handler, grace time.Duration) error {
	streams, endStreams := context.WithCancel(context.Background())
	defer endStreams()
	srv := web.HTTPServer(handler, streams, web.RequestDeadline)
	srv.RegisterOnShutdown(func() { time.AfterFunc(answerWindow, endStreams) })
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	log.Printf("portal %s listening on %s", version, ln.Addr())
	select {
	case err := <-served:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	log.Print("portal shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}
