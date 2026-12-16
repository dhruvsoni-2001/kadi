// Command kadi is a local-first knowledge graph engine.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set by release builds.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintln(stdout, "kadi", version)
		return 0
	}
	fmt.Fprintln(stderr, "usage: kadi version")
	return 2
}
