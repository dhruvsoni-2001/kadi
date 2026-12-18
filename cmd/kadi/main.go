// Command kadi is a local-first knowledge graph engine.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/dhruvsoni-2001/kadi/internal/app"
	"github.com/dhruvsoni-2001/kadi/internal/security/keys"
)

// version is set by release builds.
var version = "dev"

const usage = `usage:
  kadi                     open the desktop app (Windows)
  kadi app [folder]        open the desktop app with a folder

  kadi index [folder]      read a folder of code, or read it again after changes
  kadi view                show the graph in your browser
  kadi serve               answer an AI agent (MCP on standard input and output)

  kadi overview            describe the folder
  kadi search <words>      find functions, types, files and document sections
  kadi show <name>         show one of them, with what it is linked to
  kadi flow <name>         show what a function runs, in order
  kadi callers <name>      show what could break if a function changes
  kadi order <file>        show which files load before a file
  kadi entries             list where the code can start
  kadi audit               show what agents asked

  Add -C <folder> after a command to use another folder than the current one,
  and -all to show what flow and entries hide. With view, -no-browser only
  prints the address.

  kadi key create          create the key that encrypts your databases
  kadi key backup <file>   save a copy of the key; keep it somewhere safe
  kadi key restore <file>  load the key from a copy

  kadi model install       download a small model (18 MB) to search by meaning
  kadi model add <folder>  use a model that is already on this computer

  kadi version             show the version
`

var errUsage = errors.New("unknown command")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := command(ctx, args, stdout, stderr)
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

func command(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 && app.Supported {
		return startApp(ctx, "", false)
	}
	if len(args) > 0 && args[0] != "key" && args[0] != "model" && args[0] != "version" {
		return graphCommand(ctx, args, stdout, stderr)
	}
	var name, file string
	const reindex = "Model installed. Run kadi index again in each folder, and restart kadi serve, to use it."
	switch {
	case len(args) == 1:
		name = args[0]
	case len(args) == 2:
		name = args[0] + " " + args[1]
	case len(args) == 3:
		name, file = args[0]+" "+args[1]+" <path>", args[2]
	}
	var err error
	var message string
	switch name {
	case "version":
		message = "kadi " + version
	case "key create":
		err = keys.Create()
		message = "Key created. Save a copy with: kadi key backup <file>\nWithout the key, your databases can't be opened."
	case "key backup <path>":
		err = keys.Backup(file)
		message = "Key saved to " + file + ". Anyone with this file can open your databases, so keep it somewhere safe."
	case "key restore <path>":
		err = keys.Restore(file)
		message = "Key restored."
	case "model install":
		err = fetchModel(ctx, blink)
		message = reindex
	case "model add <path>":
		err = addModel(file)
		message = reindex
	default:
		return errUsage
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, message)
	return err
}
