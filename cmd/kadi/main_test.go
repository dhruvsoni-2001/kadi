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
		{"help", []string{"help"}, 2, "", usage}, // no command at all opens the app on Windows
		{"app with two folders", []string{"app", "a", "b"}, 2, "", usage},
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

// The whole way: a folder of code goes in, and answers come out.
func TestGraphCommands(t *testing.T) {
	t.Setenv("KADI_KEY", strings.Repeat("ab", 32))
	for _, name := range []string{"LocalAppData", "XDG_CACHE_HOME", "HOME"} { // keep the database out of the real folder
		t.Setenv(name, t.TempDir())
	}
	folder := filepath.Join(t.TempDir(), "shop")
	for name, text := range map[string]string{
		"main.py":      "from users import find_user\n\ndef login(name):\n    user = find_user(name)\n    if user: greet(user)\n\ndef greet(user): print(user)\n\nif __name__ == '__main__': login('a')\n",
		"users.py":     "def find_user(name):\n    \"\"\"Looks up one person.\"\"\"\n",
		"sub/empty.md": "",
	} {
		file := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(folder, "sub") // the folder above it is the indexed one
	for _, tt := range []struct {
		args []string
		code int
		want []string // in this order
	}{
		{[]string{"flow", "-C", folder, "login"}, 1, []string{"not indexed yet; run: kadi index"}},
		{[]string{"index", folder}, 0, []string{"files      3 (2 code, 1 documents, 0 web, 0 skipped)", "3 functions, 6 nodes", "calls      4 (3 lead"}},
		{[]string{"flow", "-C", sub, "main.py"}, 0, []string{
			"main.py", "1  login  main.py:3", "1.1  find_user  users.py:1", "1.2  greet  main.py:7  (if: user)", "1 calls to libraries"}},
		{[]string{"flow", "-C", sub, "-all", "greet"}, 0, []string{"1  print  outside this folder"}},
		{[]string{"callers", "-C", sub, "find_user"}, 0, []string{"1  login", "2  main.py"}},
		{[]string{"show", "-C", sub, "greet"}, 0, []string{"Called by:", "login  line 3", "def greet(user): print(user)"}},
		{[]string{"overview", "-C", sub}, 0, []string{"python 2", "function 3"}},
		{[]string{"audit", "-C", sub}, 0, []string{"0 requests by agents"}},
		{[]string{"order", "-C", sub, "main.py"}, 0, []string{"1  users.py", "2  main.py"}},
		{[]string{"entries", "-C", sub}, 0, []string{"main  main.py"}},
		{[]string{"search", "-C", sub, "person"}, 0, []string{"find_user", "Looks up one person."}},
		{[]string{"flow", "-C", sub, "nothing"}, 1, []string{"search for it first"}},
		{[]string{"flow", "-C", sub}, 2, []string{"usage:"}},
	} {
		code, stdout, stderr := runCommand(tt.args...)
		rest := stdout + stderr
		for _, want := range tt.want {
			_, after, found := strings.Cut(rest, want)
			if !found || code != tt.code {
				t.Fatalf("%v: code %d, want %d with %q in order; output:\n%s%s", tt.args, code, tt.code, want, stdout, stderr)
			}
			rest = after
		}
	}
}
