// Command ssh-relay runs in a Box beside sshd and keeps ssh sessions alive
// across cuts. "serve" is the daemon; "attach" is what the runner execs for
// each transport, piping stdin and stdout to the daemon.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"syscall"

	"github.com/IniZio/moor/internal/sshrelay"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ssh-relay:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || (args[0] != "serve" && args[0] != "attach") {
		return errors.New("usage: ssh-relay serve|attach -socket PATH [-target HOST:PORT]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	socket := fs.String("socket", "", "the relay's unix socket")
	target := fs.String("target", "127.0.0.1:2222", "sshd's address")
	detach := fs.Bool("detach", false, "serve: start the daemon in a new session and return")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *socket == "" {
		return errors.New("-socket is required")
	}
	if args[0] == "attach" {
		return sshrelay.Attach(*socket, os.Stdin, os.Stdout, func() error {
			return self(nil, "serve", "-socket", *socket, "-target", *target, "-detach").Run()
		})
	}
	if *detach {
		log, err := os.OpenFile(*socket+".log", os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer func() { _ = log.Close() }()
		return self(log, "serve", "-socket", *socket, "-target", *target).Start()
	}
	return serve(*socket, *target)
}

// self runs this binary in a new session with stdin on /dev/null, so a
// daemon holds none of the caller's pipes. attach waits for the -detach
// child, which starts the daemon and exits: a double fork that reaps.
func self(out *os.File, args ...string) *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	cmd := exec.Command(exe, args...)
	if out != nil {
		cmd.Stdout, cmd.Stderr = out, out
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func serve(socket, target string) error {
	lock, err := os.OpenFile(socket+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return fmt.Errorf("lock %s: %w", lock.Name(), err)
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	return sshrelay.New(sshrelay.Config{Target: target, Log: slog.Default()}).Serve(ln)
}
