package app

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestCommandLine(t *testing.T) {
	for _, tt := range []struct {
		l    launch
		want string // "" for an error
	}{
		{launch{program: `C:\a b\x.exe`, args: []string{"-c", "d e"}}, `"C:\a b\x.exe" -c "d e"`},
		{launch{program: `C:\a b\x.cmd`, args: []string{"-c", "k={a='C:\\x & y'}"}}, `cmd.exe" /d /s /c ""C:\a b\x.cmd" "-c" "k={a='C:\x & y'}""`},
		{launch{program: `C:\x.cmd`, args: []string{`a" & calc "`}}, ""},
		{launch{program: `C:\x.cmd`, args: []string{"%PATH%"}}, ""},
		{launch{program: `C:\x.cmd`, args: []string{`C:\`}}, ""},
		{launch{program: `C:\%x%\x.cmd`}, ""},
	} {
		got, err := commandLine(tt.l)
		if (err != nil) != (tt.want == "") || !strings.HasSuffix(got, tt.want) {
			t.Errorf("%+v: %q, error %v, want %q", tt.l, got, err, tt.want)
		}
	}
}

func TestEnvironment(t *testing.T) {
	t.Setenv("Kadi_Test", "old")
	block := string(utf16.Decode(environment([]string{"KADI_TEST=new"})))
	if list := strings.Split(block, "\x00"); !slices.Contains(list, "KADI_TEST=new") || strings.Contains(block, "=old") {
		t.Error("the new value doesn't replace the old one")
	}
	if !strings.HasSuffix(block, "\x00\x00") {
		t.Error("the block has no end")
	}
}
