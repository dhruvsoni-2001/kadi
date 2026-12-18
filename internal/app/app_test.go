package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/ingest"
	"github.com/dhruvsoni-2001/kadi/internal/query"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// tester talks to an app as its page does.
type tester struct {
	*testing.T
	app   *app
	token string
}

func start(t *testing.T) *tester {
	t.Setenv("KADI_KEY", strings.Repeat("ab", 32)) // never the real one
	databases := t.TempDir()
	a := newApp(Options{
		Data: t.TempDir(), Program: filepath.Join(t.TempDir(), "kadi"),
		Open: func(ctx context.Context, folder string) (*query.Engine, bool, error) {
			name := filepath.Join(databases, filepath.Base(folder)+".db")
			_, err := os.Stat(name)
			s, openErr := store.Open(ctx, name, bytes.Repeat([]byte{7}, store.KeySize))
			return &query.Engine{Store: s, Folder: folder}, err == nil, openErr
		},
		Index: func(ctx context.Context, e *query.Engine) (bool, error) {
			r, err := ingest.Run(ctx, e.Store, nil, e.Folder, "r")
			return r.Written+r.Deleted > 0, err
		},
	})
	t.Cleanup(func() {
		if err := a.close(); err != nil {
			t.Error(err)
		}
	})
	c := &tester{T: t, app: a}
	_, code, _ := strings.Cut(a.server.Address(), "#")
	status, token := c.send("POST", "/api/start", code)
	if status != 200 {
		t.Fatalf("start: %d %s", status, token)
	}
	c.token = token
	return c
}

func (c *tester) send(method, path, body string) (int, string) {
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+c.token)
	w := httptest.NewRecorder()
	c.app.server.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// want sends a request and reads the answer into to, if that is not nil.
func (c *tester) want(status int, method, path string, body, to any) string {
	c.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		c.Fatal(err)
	}
	got, text := c.send(method, path, string(data))
	if got != status {
		c.Fatalf("%s: status %d, want %d: %s", path, got, status, text)
	}
	if to != nil {
		if err := json.Unmarshal([]byte(text), to); err != nil {
			c.Fatalf("%s: %v in %s", path, err, text)
		}
	}
	return text
}

func folder(t *testing.T, name, code string) string {
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.py"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpeningFolders(t *testing.T) {
	c := start(t)
	one, two := folder(t, "one", "def first(): pass\n"), folder(t, "two", "def second(): pass\n")
	ask := func(name string) any { return map[string]string{"folder": name} }

	c.want(400, "POST", "/api/view", map[string]any{}, nil) // nothing is open
	c.want(400, "POST", "/api/app/update", nil, nil)
	for _, bad := range []string{"", "one", filepath.Join(one, "main.py"), filepath.Join(one, "nothing"), filepath.VolumeName(one) + string(filepath.Separator)} {
		c.want(400, "POST", "/api/app/open", ask(bad), nil)
	}

	var opened struct{ Known bool }
	c.want(200, "POST", "/api/app/open", ask(one), &opened)
	if opened.Known {
		t.Error("a new folder was known")
	}
	if text := c.want(200, "GET", "/api/search?q=first", nil, nil); !strings.Contains(text, "first") {
		t.Errorf("a new folder was not read: %s", text)
	}
	c.want(200, "POST", "/api/app/open", ask(two), nil)
	if text := c.want(200, "GET", "/api/search?q=first", nil, nil); strings.Contains(text, "first") {
		t.Errorf("the folder before still shows: %s", text)
	}
	c.want(200, "POST", "/api/app/open", ask(one), &opened)
	if !opened.Known {
		t.Error("the folder was forgotten")
	}

	var changed bool
	if c.want(200, "POST", "/api/app/update", nil, &changed); changed {
		t.Error("nothing changed, but the update says so")
	}
	if err := os.WriteFile(filepath.Join(one, "more.py"), []byte("def third(): pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c.want(200, "POST", "/api/app/update", nil, &changed); !changed {
		t.Error("the change was not seen")
	}

	var state struct {
		Key    bool
		Folder string
		Recent []string
	}
	c.want(200, "GET", "/api/app/state", nil, &state)
	if !state.Key || state.Folder != one || len(state.Recent) != 2 || state.Recent[0] != one || state.Recent[1] != two {
		t.Errorf("state %+v", state)
	}
}

// The page closes the app only through quit, and only with the token.
func TestQuitClosesTheWindow(t *testing.T) {
	c := start(t)
	quits := 0
	c.app.quit = func() { quits++ }
	if status, _ := c.send("GET", "/api/app/quit", ""); status == 200 {
		t.Error("quit answers GET")
	}
	token := c.token
	c.token = "wrong"
	c.want(401, "POST", "/api/app/quit", nil, nil)
	if quits != 0 {
		t.Fatal("quit ran without the token")
	}
	c.token = token
	c.want(200, "POST", "/api/app/quit", nil, nil)
	if quits != 1 {
		t.Errorf("quit ran %d times, want 1", quits)
	}
}

// Without the token, nothing works, and above all no program starts.
func TestTheTokenIsNeeded(t *testing.T) {
	c := start(t)
	c.token = ""
	for _, path := range []string{"app/choose", "app/open", "app/update", "app/key", "app/backup", "app/quit", "terminal/start", "terminal/write", "terminal/size", "terminal/stop"} {
		c.want(401, "POST", "/api/"+path, nil, nil)
	}
	c.want(401, "GET", "/api/app/state", nil, nil)
	c.want(401, "GET", "/api/terminal/read?id=1", nil, nil)
}

func TestAgentsAreToldAboutKadi(t *testing.T) {
	kadi, dir := filepath.Join("bin dir", "kadi"), "my code"
	for _, g := range agents {
		if g.id == "terminal" {
			continue
		}
		var saved []byte
		l, err := g.connect(connection{kadi, dir, func(_ string, content any) (string, error) {
			var err error
			saved, err = json.Marshal(content)
			return "settings.json", err
		}})
		if err != nil {
			t.Fatalf("%s: %v", g.id, err)
		}
		all := strings.ReplaceAll(strings.Join(append(append(l.args, l.env...), string(saved)), "\n"), `\\`, `\`)
		for _, part := range []string{kadi, "serve", "-C", dir} {
			if !strings.Contains(all, part) {
				t.Errorf("%s: %q is missing in %s", g.id, part, all)
			}
		}
		if saved != nil && !strings.Contains(strings.Join(append(l.args, l.env...), "\n"), "settings.json") {
			t.Errorf("%s doesn't get its settings", g.id)
		}
	}
	c := start(t)
	if _, _, err := c.app.prepare("rm", dir); err == nil {
		t.Error("an unknown program was accepted")
	}
}

// fakeConsole answers each input with the same text.
type fakeConsole struct {
	output chan []byte
	done   chan struct{}
}

func (f *fakeConsole) Read(p []byte) (int, error) {
	select {
	case data := <-f.output:
		return copy(p, data), nil
	case <-f.done:
		return 0, errors.New("closed")
	}
}
func (f *fakeConsole) Write(p []byte) (int, error) { f.output <- bytes.Clone(p); return len(p), nil }
func (f *fakeConsole) Resize(int, int) error       { return nil }
func (f *fakeConsole) Close() {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
}

func TestTerminalOutput(t *testing.T) {
	f := &fakeConsole{make(chan []byte), make(chan struct{})}
	term := &terminal{console: f, changed: make(chan struct{})}
	go term.follow()
	if data, next, ended := term.read(t.Context(), 0, time.Millisecond); len(data) != 0 || next != 0 || ended {
		t.Errorf("at the start: %q, %d, %v", data, next, ended)
	}
	f.Write([]byte("hello"))
	data, next, _ := term.read(t.Context(), 0, time.Minute)
	if string(data) != "hello" || next != 5 {
		t.Errorf("%q, %d", data, next)
	}
	go f.Write([]byte(" there"))
	if data, next, _ = term.read(t.Context(), next, time.Minute); string(data) != " there" || next != 11 {
		t.Errorf("then %q, %d", data, next)
	}
	block := bytes.Repeat([]byte("x"), 32<<10)
	for range maxOutput/len(block) + 1 {
		f.Write(block)
	}
	f.Close()
	for ended := false; !ended; {
		data, next, ended = term.read(t.Context(), 0, time.Minute)
	}
	if want := int64(11 + maxOutput + len(block)); len(data) != maxOutput || next != want {
		t.Errorf("after a lot of output: %d bytes up to %d, want %d up to %d", len(data), next, maxOutput, want)
	}
}

// TestRealTerminal types into a real shell.
func TestRealTerminal(t *testing.T) {
	if !Supported {
		t.Skip("no terminals on this system")
	}
	c := start(t)
	dir := folder(t, "a folder", "")
	c.want(400, "POST", "/api/terminal/start", map[string]any{"agent": "terminal"}, nil) // no folder yet
	c.want(200, "POST", "/api/app/open", map[string]string{"folder": dir}, nil)
	var term struct{ ID int }
	c.want(200, "POST", "/api/terminal/start", map[string]any{"agent": "terminal", "cols": 200, "rows": 30}, &term)
	c.want(200, "POST", "/api/terminal/size", map[string]any{"id": term.ID, "cols": 220, "rows": 40}, nil)
	c.want(200, "POST", "/api/terminal/write", map[string]any{"id": term.ID, "data": "echo \"sum $(40+2) in $(Split-Path -Leaf $PWD)\"; exit\r"}, nil)
	var output strings.Builder
	for from, ended := int64(0), false; !ended; {
		var part struct {
			Data  string
			Next  int64
			Ended bool
		}
		path := "/api/terminal/read?id=1&from=" + string(mustJSON(from))
		c.want(200, "GET", path, nil, &part)
		data, err := base64.StdEncoding.DecodeString(part.Data)
		if err != nil {
			t.Fatal(err)
		}
		output.Write(data)
		from, ended = part.Next, part.Ended
	}
	if !strings.Contains(output.String(), "sum 42 in a folder") {
		t.Errorf("output %q", output.String())
	}
	if n := c.app.running(); n != 0 {
		t.Errorf("%d programs still run", n)
	}
	c.want(200, "POST", "/api/terminal/stop", map[string]int{"id": term.ID}, nil)
	c.want(400, "POST", "/api/terminal/write", map[string]any{"id": term.ID, "data": "x"}, nil)
}

func mustJSON(v any) []byte { data, _ := json.Marshal(v); return data }
