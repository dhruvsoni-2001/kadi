//go:build !windows || !amd64

package app

import "context"

// Run shows the window until the user closes it.
func Run(context.Context, Options) error { return ErrUnsupported }

func startConsole(launch, string, int, int) (console, error) { return nil, ErrUnsupported }

// Supported says whether the app works on this system.
const Supported = false

// Detach starts a program that outlives this one.
func Detach(string, []string) error { return ErrUnsupported }

// Report shows a problem to a user who has no terminal.
func Report(err error) error { return err }
