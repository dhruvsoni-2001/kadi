// Package app is the desktop app: one window with the graph of a folder, and
// terminals in which AI agents work on that folder.
//
// The page of the window is the one of package web. Its requests never leave
// the program: the window hands them to the handler directly, so there is no
// port that another program could reach.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/query"
	"github.com/dhruvsoni-2001/kadi/internal/security/keys"
	"github.com/dhruvsoni-2001/kadi/internal/web"
)

// host is the name in the address of the page. Names ending in .localhost never
// leave the computer, and the window answers this one itself.
const host = "kadi.localhost"

const (
	maxRecent = 12
	// readWait is how long a terminal waits for output before it answers with
	// nothing, so that requests don't stay open for ever.
	readWait = 25 * time.Second
)

// ErrUnsupported means that there is no desktop app for this system yet.
var ErrUnsupported = errors.New("the desktop app is only for 64-bit Windows so far; use: kadi view")

// Options connect the app to the rest of kadi.
type Options struct {
	// Folder is opened at the start if it is not empty.
	Folder string
	// Suggest is offered at the start if no folder is opened.
	Suggest string
	// Data is where the app keeps its own files.
	Data string
	// Program is the path of kadi itself, which agents start to ask it.
	Program string
	// Open opens the graph of a folder. It says whether the folder was read
	// before.
	Open func(ctx context.Context, folder string) (e *query.Engine, known bool, err error)
	// Index reads the folder of an open graph and says whether anything changed.
	Index func(ctx context.Context, e *query.Engine) (changed bool, err error)
}

type app struct {
	Options
	server *web.Server
	// ask shows a dialog to choose a folder. It returns "" if the user cancels.
	ask func(title string) (string, error)
	// title shows the name of the open folder on the window.
	title func(string)
	// quit closes the window, after the page asked the user.
	quit func()

	opening sync.Mutex // held while a folder is opened or read
	engine  *query.Engine

	mu        sync.Mutex
	folder    string
	terminals []*terminal
	last      int // number of the newest terminal
	closed    bool
}

func newApp(o Options) *app {
	a := &app{Options: o, server: web.NewServer(host), title: func(string) {}, quit: func() {}}
	a.server.AllowInlineStyles()
	for pattern, handle := range map[string]func(*http.Request) (any, error){
		"GET /api/app/state":       a.state,
		"POST /api/app/choose":     a.choose,
		"POST /api/app/open":       a.open,
		"POST /api/app/update":     a.update,
		"POST /api/app/key":        a.createKey,
		"POST /api/app/backup":     a.backUpKey,
		"POST /api/app/quit":       a.quitApp,
		"GET /api/terminal/read":   a.readTerminal,
		"POST /api/terminal/start": a.startTerminal,
		"POST /api/terminal/write": a.writeTerminal,
		"POST /api/terminal/size":  a.resizeTerminal,
		"POST /api/terminal/stop":  a.stopTerminal,
	} {
		a.server.Handle(pattern, handle)
	}
	return a
}

// close ends the terminals and closes the graph.
func (a *app) close() error {
	a.mu.Lock()
	a.closed = true
	all := a.terminals
	a.mu.Unlock()
	for _, t := range all {
		t.stop()
	}
	// Give the programs a moment to end by themselves.
	for end := time.Now().Add(3 * time.Second); a.running() > 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	a.opening.Lock() // an update ends when its context does
	defer a.opening.Unlock()
	a.server.Show(nil, "")
	if a.engine == nil {
		return nil
	}
	err := a.engine.Store.Close()
	a.engine = nil
	return err
}

func read(r *http.Request, to any) error {
	if err := json.NewDecoder(r.Body).Decode(to); err != nil {
		return fmt.Errorf("%w: the request can't be read", web.ErrRequest)
	}
	return nil
}

type agentState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	About string `json:"about"`
	Found bool   `json:"found"`
}

type terminalState struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
}

func (a *app) state(*http.Request) (any, error) {
	hasKey := true
	if _, err := keys.Load(); errors.Is(err, keys.ErrNoKey) {
		hasKey = false
	} else if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	answer := struct {
		Key       bool            `json:"key"`
		Folder    string          `json:"folder"`
		Start     string          `json:"start"`
		Suggest   string          `json:"suggest"`
		Recent    []string        `json:"recent"`
		Agents    []agentState    `json:"agents"`
		Terminals []terminalState `json:"terminals"`
	}{hasKey, a.folder, a.Folder, a.Suggest, a.recent(), nil, []terminalState{}}
	for _, g := range agents {
		_, err := find(g.program)
		answer.Agents = append(answer.Agents, agentState{g.id, g.name, g.about, err == nil})
	}
	for _, t := range a.terminals {
		answer.Terminals = append(answer.Terminals, terminalState{t.id, t.name, t.folder})
	}
	return answer, nil
}

func (a *app) choose(*http.Request) (any, error) {
	return a.ask("Choose the folder to open")
}

// open shows a folder. If kadi has not read it before, it does that first.
func (a *app) open(r *http.Request) (any, error) {
	var ask struct{ Folder string }
	if err := read(r, &ask); err != nil {
		return nil, err
	}
	info, err := os.Stat(ask.Folder)
	if err != nil || !info.IsDir() || !filepath.IsAbs(ask.Folder) {
		return nil, fmt.Errorf("%w: there is no folder %s", web.ErrRequest, ask.Folder)
	}
	if filepath.Dir(ask.Folder) == ask.Folder {
		return nil, fmt.Errorf("%w: choose a folder, not a whole drive", web.ErrRequest)
	}
	a.opening.Lock()
	defer a.opening.Unlock()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	e, known, err := a.Open(r.Context(), ask.Folder)
	if err != nil {
		return nil, err
	}
	if !known {
		if _, err := a.Index(r.Context(), e); err != nil {
			return nil, errors.Join(err, e.Store.Close())
		}
	}
	old := a.server.Show(e, filepath.Base(e.Folder))
	a.engine = e
	a.mu.Lock()
	a.folder = e.Folder
	err = a.remember(e.Folder)
	a.mu.Unlock()
	a.title(filepath.Base(e.Folder))
	if old != nil {
		err = errors.Join(err, old.Store.Close())
	}
	return struct {
		Folder string `json:"folder"`
		Known  bool   `json:"known"` // it may have changed since
	}{e.Folder, known}, err
}

// update reads the open folder again.
func (a *app) update(r *http.Request) (any, error) {
	a.opening.Lock()
	defer a.opening.Unlock()
	if a.engine == nil {
		return nil, fmt.Errorf("%w: open a folder first", web.ErrRequest)
	}
	return a.Index(r.Context(), a.engine)
}

func (a *app) createKey(*http.Request) (any, error) { return nil, keys.Create() }

func (a *app) backUpKey(*http.Request) (any, error) {
	folder, err := a.ask("Choose where to save the copy of the key")
	if err != nil || folder == "" {
		return "", err
	}
	file := filepath.Join(folder, "kadi-key-backup.txt")
	if err := keys.Backup(file); err != nil {
		return "", err
	}
	return file, nil
}

func (a *app) recentFile() string { return filepath.Join(a.Data, "folders.json") }

// recent returns the folders opened last that still exist.
func (a *app) recent() []string {
	list := []string{}
	data, err := os.ReadFile(a.recentFile())
	if err != nil || json.Unmarshal(data, &list) != nil {
		return []string{} // nothing opened yet, or the file is damaged
	}
	return slices.DeleteFunc(list, func(name string) bool {
		info, err := os.Stat(name)
		return err != nil || !info.IsDir()
	})
}

func (a *app) remember(folder string) error {
	list := slices.DeleteFunc(a.recent(), func(name string) bool { return strings.EqualFold(name, folder) })
	list = append([]string{folder}, list...)
	data, err := json.Marshal(list[:min(len(list), maxRecent)])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.Data, 0o700); err != nil {
		return err
	}
	return os.WriteFile(a.recentFile(), data, 0o600)
}

// quitApp closes the app when the user said so in the page.
func (a *app) quitApp(*http.Request) (any, error) {
	a.quit()
	return nil, nil
}
