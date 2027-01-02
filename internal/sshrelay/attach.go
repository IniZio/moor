package sshrelay

import (
	"fmt"
	"io"
	"net"
	"time"
)

// Attach pipes in and out to the relay on socket until in closes or the relay
// hangs up. When no relay answers it calls start, then dials again.
func Attach(socket string, in io.Reader, out io.Writer, start func() error) error {
	c, err := net.Dial("unix", socket)
	if err != nil {
		if err := start(); err != nil {
			return fmt.Errorf("sshrelay: start serve: %w", err)
		}
		for range 50 {
			if c, err = net.Dial("unix", socket); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			return fmt.Errorf("sshrelay: dial %s: %w", socket, err)
		}
	}
	defer func() { _ = c.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(c, in); done <- struct{}{} }()
	go func() { _, _ = io.Copy(out, c); done <- struct{}{} }()
	<-done
	return nil
}
