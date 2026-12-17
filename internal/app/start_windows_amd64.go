package app

import (
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Supported says whether the app works on this system.
const Supported = true

// Detach starts a program that outlives this one. It gets a hidden console, so
// that programs which it starts don't open one.
func Detach(program string, args []string) error {
	command := exec.Command(program, args...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := command.Start(); err != nil {
		return fmt.Errorf("open the app: %w", err)
	}
	return command.Process.Release()
}

// Report shows a problem to a user who has no terminal.
func Report(err error) error {
	if err != nil {
		if text, e := windows.UTF16PtrFromString(err.Error()); e == nil {
			const problem = 0x10
			windows.MessageBox(0, text, windows.StringToUTF16Ptr("kadi"), problem)
		}
	}
	return err
}
