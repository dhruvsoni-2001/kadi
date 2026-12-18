package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/web"
)

const (
	maxTerminals = 12
	maxOutput    = 1 << 20 // kept for each terminal
)

// console is a running program with a terminal around it.
type console interface {
	io.ReadWriter
	Resize(cols, rows int) error
	// Close closes the terminal, which ends the programs in it. It can be
	// called more than once.
	Close()
}

// terminal keeps the newest output of a console. Readers say how far they are,
// so a page that was loaded again can catch up.
type terminal struct {
	id           int
	name, folder string
	console      console

	mu      sync.Mutex
	output  []byte
	dropped int64         // bytes that came before output
	changed chan struct{} // closed when there is more to read
	ended   bool
}

// follow collects the output until the program ends.
func (t *terminal) follow() {
	part := make([]byte, 32<<10)
	for {
		n, err := t.console.Read(part)
		t.mu.Lock()
		t.output = append(t.output, part[:n]...)
		if extra := len(t.output) - maxOutput; extra > 0 {
			t.output = append([]byte(nil), t.output[extra:]...)
			t.dropped += int64(extra)
		}
		t.ended = err != nil
		close(t.changed)
		t.changed = make(chan struct{})
		t.mu.Unlock()
		if err != nil {
			t.console.Close()
			return
		}
	}
}

func (t *terminal) stop() { t.console.Close() }

// read returns the output after the first from bytes, and how far that is. It
// waits if there is none yet.
func (t *terminal) read(ctx context.Context, from int64, wait time.Duration) (data []byte, next int64, ended bool) {
	timeout := time.After(wait)
	for {
		t.mu.Lock()
		next = t.dropped + int64(len(t.output))
		start := min(max(from-t.dropped, 0), int64(len(t.output)))
		data = append([]byte(nil), t.output[start:]...)
		ended, changed := t.ended, t.changed
		t.mu.Unlock()
		if len(data) > 0 || ended {
			return data, next, ended
		}
		select {
		case <-changed:
		case <-timeout:
			return nil, next, false
		case <-ctx.Done():
			return nil, next, false
		}
	}
}

func size(cols, rows int) (int, int) { return min(max(cols, 20), 500), min(max(rows, 5), 300) }

func (a *app) startTerminal(r *http.Request) (any, error) {
	var ask struct {
		Agent      string
		Cols, Rows int
	}
	if err := read(r, &ask); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.closed:
		return nil, errors.New("kadi is closing")
	case a.folder == "":
		return nil, fmt.Errorf("%w: open a folder first", web.ErrRequest)
	case len(a.terminals) >= maxTerminals:
		return nil, fmt.Errorf("%w: close a terminal first; there are %d", web.ErrRequest, maxTerminals)
	}
	g, l, err := a.prepare(ask.Agent, a.folder)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", web.ErrRequest, err)
	}
	cols, rows := size(ask.Cols, ask.Rows)
	c, err := startConsole(l, a.folder, cols, rows)
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", g.name, err)
	}
	a.last++
	t := &terminal{id: a.last, name: g.name, folder: a.folder, console: c, changed: make(chan struct{})}
	a.terminals = append(a.terminals, t)
	go t.follow()
	return terminalState{t.id, t.name, t.folder}, nil
}

func (a *app) terminal(id int) (*terminal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.terminals {
		if t.id == id {
			return t, nil
		}
	}
	return nil, fmt.Errorf("%w: this terminal is closed", web.ErrRequest)
}

// running counts the programs that would end with the app.
func (a *app) running() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, t := range a.terminals {
		t.mu.Lock()
		if !t.ended {
			n++
		}
		t.mu.Unlock()
	}
	return n
}

func (a *app) readTerminal(r *http.Request) (any, error) {
	id, _ := strconv.Atoi(r.FormValue("id")) // 0 is never used
	from, _ := strconv.ParseInt(r.FormValue("from"), 10, 64)
	t, err := a.terminal(id)
	if err != nil {
		return nil, err
	}
	data, next, ended := t.read(r.Context(), from, readWait)
	return struct {
		Data  string `json:"data"`
		Next  int64  `json:"next"`
		Ended bool   `json:"ended"`
	}{base64.StdEncoding.EncodeToString(data), next, ended}, nil
}

func (a *app) writeTerminal(r *http.Request) (any, error) {
	var ask struct {
		ID   int
		Data string
	}
	if err := read(r, &ask); err != nil {
		return nil, err
	}
	t, err := a.terminal(ask.ID)
	if err != nil {
		return nil, err
	}
	_, err = io.WriteString(t.console, ask.Data)
	return nil, err
}

func (a *app) resizeTerminal(r *http.Request) (any, error) {
	var ask struct{ ID, Cols, Rows int }
	if err := read(r, &ask); err != nil {
		return nil, err
	}
	t, err := a.terminal(ask.ID)
	if err != nil {
		return nil, err
	}
	cols, rows := size(ask.Cols, ask.Rows)
	return nil, t.console.Resize(cols, rows)
}

// stopTerminal ends the program and forgets the terminal.
func (a *app) stopTerminal(r *http.Request) (any, error) {
	var ask struct{ ID int }
	if err := read(r, &ask); err != nil {
		return nil, err
	}
	t, err := a.terminal(ask.ID)
	if err != nil {
		return nil, err
	}
	t.stop()
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, other := range a.terminals {
		if other == t {
			a.terminals = append(a.terminals[:i:i], a.terminals[i+1:]...)
			break
		}
	}
	return nil, nil
}
