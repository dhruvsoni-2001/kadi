package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// pseudoConsole is a program in a Windows pseudo console.
type pseudoConsole struct {
	input, output *os.File

	mu     sync.Mutex // guards the two below
	handle windows.Handle
	closed bool
}

// commandLine returns what Windows needs to start a program. Scripts need
// cmd.exe, which reads some characters in its own way.
func commandLine(l launch) (string, error) {
	line := windows.ComposeCommandLine(append([]string{l.program}, l.args...))
	switch strings.ToLower(filepath.Ext(l.program)) {
	case ".exe", ".com":
		return line, nil
	}
	line = `"` + l.program + `"`
	for _, arg := range l.args {
		if strings.ContainsAny(arg, "\"%\r\n") || strings.HasSuffix(arg, `\`) {
			return "", errors.New("a path with % or \" can't be used with this agent")
		}
		line += ` "` + arg + `"`
	}
	if strings.ContainsAny(l.program, "\"%") {
		return "", errors.New("the agent is in a folder with % in its path")
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`"%s" /d /s /c "%s"`, filepath.Join(system, "cmd.exe"), line), nil
}

// environment returns the variables of kadi and then more, which win.
func environment(more []string) []uint16 {
	list := os.Environ()
	for _, m := range more {
		name, _, _ := strings.Cut(m, "=")
		for i := 0; i < len(list); i++ {
			if old, _, _ := strings.Cut(list[i], "="); strings.EqualFold(old, name) {
				list = append(list[:i], list[i+1:]...)
				i--
			}
		}
		list = append(list, m)
	}
	var block []uint16
	for _, v := range list {
		block = append(append(block, utf16.Encode([]rune(v))...), 0)
	}
	return append(block, 0)
}

func startConsole(l launch, folder string, cols, rows int) (_ console, err error) {
	line, err := commandLine(l)
	if err != nil {
		return nil, err
	}
	lineText, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	folderText, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return nil, err
	}

	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, err
	}
	c := &pseudoConsole{input: os.NewFile(uintptr(inWrite), "input"), output: os.NewFile(uintptr(outRead), "output")}
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inRead, outWrite, 0, &c.handle)
	// The console has its own copies of these.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	if err != nil {
		c.input.Close()
		c.output.Close()
		return nil, fmt.Errorf("make a terminal: %w", err)
	}
	defer func() {
		if err != nil {
			c.Close()
			c.output.Close()
		}
	}()

	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	// The value of this attribute is the handle itself, not a pointer to it.
	if err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&c.handle)), unsafe.Sizeof(c.handle)); err != nil {
		return nil, err
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Flags = windows.STARTF_USESTDHANDLES // none, so that it doesn't get those of kadi
	block := environment(l.env)
	var process windows.ProcessInformation
	err = windows.CreateProcess(nil, lineText, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT,
		&block[0], folderText, &start.StartupInfo, &process)
	if err != nil {
		return nil, err
	}
	windows.CloseHandle(process.Thread)
	go func() {
		windows.WaitForSingleObject(process.Process, windows.INFINITE)
		windows.CloseHandle(process.Process)
		c.Close()
	}()
	return c, nil
}

func (c *pseudoConsole) Read(p []byte) (int, error)  { return c.output.Read(p) }
func (c *pseudoConsole) Write(p []byte) (int, error) { return c.input.Write(p) }

func (c *pseudoConsole) Resize(cols, rows int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	return windows.ResizePseudoConsole(c.handle, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// Close closes the terminal, as a terminal window does. The programs in it are
// told, and end. One that detached itself goes on, such as an agent that is
// installing its own update, which would break if it was stopped halfway.
//
// Windows waits until the last output is read. Then the reader sees the end.
func (c *pseudoConsole) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	c.input.Close()
	go windows.ClosePseudoConsole(c.handle)
}
