// Command kadi is a local-first knowledge graph engine.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/dhruvsoni-2001/kadi/internal/security/keys"
)

// version is set by release builds.
var version = "dev"

const usage = `usage:
  kadi version             show the version
  kadi key create          create the key that encrypts your databases
  kadi key backup <file>   save a copy of the key; keep it somewhere safe
  kadi key restore <file>  load the key from a copy
`

var errUsage = errors.New("unknown command")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	err := command(args, stdout)
	if errors.Is(err, errUsage) {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "kadi:", err)
		return 1
	}
	return 0
}

func command(args []string, stdout io.Writer) error {
	var name, file string
	switch {
	case len(args) == 1:
		name = args[0]
	case len(args) == 2:
		name = args[0] + " " + args[1]
	case len(args) == 3:
		name, file = args[0]+" "+args[1]+" <file>", args[2]
	}
	var err error
	var message string
	switch name {
	case "version":
		message = "kadi " + version
	case "key create":
		err = keys.Create()
		message = "Key created. Save a copy with: kadi key backup <file>\nWithout the key, your databases can't be opened."
	case "key backup <file>":
		err = keys.Backup(file)
		message = "Key saved to " + file + ". Anyone with this file can open your databases, so keep it somewhere safe."
	case "key restore <file>":
		err = keys.Restore(file)
		message = "Key restored."
	default:
		return errUsage
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, message)
	return err
}
