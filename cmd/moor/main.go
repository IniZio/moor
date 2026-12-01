// Command moor is the portal's command line. "moor login" signs in through the forge's device flow, keeping the
// session in the user's config folder; "moor tasks" then lists the tasks that person sees.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/IniZio/moor/internal/cli"
)

func main() {
	dir, err := os.UserConfigDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "moor:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], cli.Env{ConfigDir: dir, Out: os.Stdout, Err: os.Stderr, Getenv: os.Getenv})
	stop()
	os.Exit(code)
}
