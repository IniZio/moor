// Command testimpact builds and reads a map of which tests run which source, so a change is tested by the tests that reach it.
//
//	testimpact collect -target ./cmd/portal -out portal.map.json.gz
//	testimpact select -map portal.map.json.gz
//	testimpact replay -maps portal=portal.map.json.gz -n 40
//	testimpact mutants -map portal.map.json.gz -n 20
//	testimpact mutate -file internal/web/x.go -key Server.handle
//
// Its exit status is 0 when it answered and 1 when it could not, and a caller that gets 1 should run every test.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: testimpact collect|select|replay|mutants|mutate|info ...")
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"collect": collectCmd, "select": selectCmd, "replay": replayCmd, "mutants": mutantsCmd, "mutate": mutateCmd, "info": infoCmd,
	}
	run, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "testimpact: unknown command %s\n", os.Args[1])
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "testimpact:", err)
		os.Exit(1)
	}
}
