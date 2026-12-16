package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func runCommand(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"version", []string{"version"}, 0, "kadi dev\n", ""},
		{"no command", nil, 2, "", usage},
		{"unknown command", []string{"nope"}, 2, "", usage},
		{"missing file", []string{"key", "backup"}, 2, "", usage},
		{"too many arguments", []string{"key", "backup", "a", "b"}, 2, "", usage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCommand(tt.args...)
			if code != tt.code || stdout != tt.stdout || stderr != tt.stderr {
				t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

func TestKeyCommands(t *testing.T) {
	keyring.MockInit() // never touch the real password store
	file := filepath.Join(t.TempDir(), "key.txt")
	step := func(wantCode int, args ...string) string {
		t.Helper()
		code, stdout, stderr := runCommand(args...)
		if code != wantCode {
			t.Fatalf("%v: code %d, want %d; stderr %q", args, code, wantCode, stderr)
		}
		return stdout + stderr
	}
	step(1, "key", "backup", file)
	output := step(0, "key", "create")
	output += step(1, "key", "create")
	output += step(0, "key", "backup", file)
	output += step(1, "key", "restore", file)
	keyring.MockInit() // a new computer
	output += step(0, "key", "restore", file)

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, strings.TrimSpace(string(data))) {
		t.Error("the key was printed")
	}
}
