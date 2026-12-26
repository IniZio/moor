// Command termscheck prints each word TERMS.md retires that the portal's text still uses, with the term to write.
// make terms runs it. It takes the repository root as its one argument, or reads the current folder.
package main

import (
	"fmt"
	"os"

	"github.com/IniZio/moor/internal/terms"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	problems, err := terms.Check(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "terms:", err)
		os.Exit(2)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, p)
		}
		fmt.Fprintln(os.Stderr, terms.Hint)
		os.Exit(1)
	}
}
