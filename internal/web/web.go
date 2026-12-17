// Package web shows a graph in the browser of the person at this computer.
//
// The server listens on 127.0.0.1 only and changes nothing. Other programs and
// websites can also reach that address, so each request for data needs a token
// that only the page opened by kadi gets.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/query"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const (
	maxRequest   = 1 << 20
	maxRelated   = 60
	maxCodeLines = 400
	maxResults   = 30
	flowDepth    = 6
	maxSteps     = 300
)

//go:embed page
var files embed.FS

// Run serves the page until ctx ends. It calls ready with the address to open.
// That address works once, so others who see it later can't use it.
func Run(ctx context.Context, e *query.Engine, name string, ready func(address string)) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start the web view: %w", err)
	}
	s := newServer(e, name, listener.Addr().String())
	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	ready("http://" + s.host + "/#" + s.code)
	select {
	case err = <-done:
		return fmt.Errorf("web view: %w", err)
	case <-ctx.Done():
	}
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(closing); err != nil {
		return errors.Join(err, server.Close())
	}
	return nil
}

type server struct {
	engine *query.Engine
	name   string
	host   string
	token  string
	routes *http.ServeMux

	mu       sync.Mutex
	code     string // swapped once for the token; then empty
	universe *universe
}

func newServer(e *query.Engine, name, host string) *server {
	s := &server{engine: e, name: name, host: host, token: rand.Text(), code: rand.Text(), routes: http.NewServeMux()}
	page, err := fs.Sub(files, "page")
	if err != nil {
		panic(err) // the name is fixed and valid
	}
	s.routes.Handle("GET /", http.FileServerFS(page))
	s.routes.HandleFunc("POST /api/start", s.start)
	s.routes.HandleFunc("POST /api/view", s.private(s.view))
	s.routes.HandleFunc("GET /api/item", s.private(s.item))
	s.routes.HandleFunc("GET /api/search", s.private(s.search))
	s.routes.HandleFunc("GET /api/flow", s.private(s.flow))
	return s
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	// A website can point its own name at 127.0.0.1. The browser then sends that
	// name here.
	if r.Host != s.host {
		http.Error(w, "unknown host", http.StatusForbidden)
		return
	}
	s.routes.ServeHTTP(w, r)
}

// private answers only requests with the token. Its handlers return what to
// send as JSON.
func (s *server) private(handle func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) != 1 {
			http.Error(w, "open this page with: kadi view", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
		answer, err := handle(r)
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "this is no longer in the graph; reload the page", http.StatusNotFound)
		case errors.Is(err, errRequest):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case err != nil:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(answer) // an error means that the page is gone
		}
	}
}

var errRequest = errors.New("the request can't be read")

func (s *server) start(w http.ResponseWriter, r *http.Request) {
	code, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100))
	s.mu.Lock()
	ok := err == nil && s.code != "" && subtle.ConstantTimeCompare(code, []byte(s.code)) == 1
	if ok {
		s.code = ""
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "this address was already used; run kadi view again", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	io.WriteString(w, s.token)
}

func (s *server) view(r *http.Request) (any, error) {
	var ask struct {
		Open   []string `json:"open"` // null: choose for me
		Reveal []string `json:"reveal"`
		Fresh  bool     `json:"fresh"` // read the graph again
	}
	if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
		return nil, errRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.universe == nil || ask.Fresh {
		graph, err := s.engine.Store.Snapshot(r.Context())
		if err != nil {
			return nil, err
		}
		s.universe = newUniverse(graph)
	}
	if ask.Open == nil {
		ask.Open = s.universe.start()
	}
	return struct {
		Name string `json:"name"`
		View
	}{s.name, s.universe.view(ask.Open, ask.Reveal)}, nil
}

// thing is a node as the page sees it.
type thing struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Line  int    `json:"line,omitempty"`
	Entry string `json:"entry,omitempty"`
}

func newThing(n store.Node) thing {
	return thing{n.Key, n.Kind, n.QualifiedName, n.Path, n.StartLine, n.Entry}
}

type related struct {
	Title string  `json:"title"`
	Items []thing `json:"items"`
	More  bool    `json:"more"`
}

func (s *server) item(r *http.Request) (any, error) {
	ctx := r.Context()
	n, err := s.engine.Store.Node(ctx, r.FormValue("key"))
	if err != nil {
		return nil, err
	}
	answer := struct {
		thing
		Signature string    `json:"signature"`
		Doc       string    `json:"doc"`
		Related   []related `json:"related"`
		Code      []string  `json:"code"`
		CodeMore  int       `json:"codeMore"` // lines left out
	}{thing: newThing(n), Signature: n.Signature, Related: []related{}, Code: []string{}}
	if n.Kind != "section" { // its text is shown as code
		answer.Doc = n.Doc
	}
	for _, q := range []struct {
		title     string
		direction store.Direction
		relation  store.Relation
	}{
		{"Calls", store.Out, store.Calls}, {"Called by", store.In, store.Calls},
		{"Imports", store.Out, store.Imports}, {"Imported by", store.In, store.Imports},
		{"Extends", store.Out, "EXTENDS"}, {"Extended by", store.In, "EXTENDS"},
		{"Mentions", store.Out, "MENTIONS"}, {"Mentioned in", store.In, "MENTIONS"},
	} {
		found, more, err := s.engine.Store.Reach(ctx, n.Key, q.direction, 1, maxRelated, q.relation)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		list := related{Title: q.title, More: more}
		for _, f := range found {
			list.Items = append(list.Items, newThing(f.Node))
		}
		answer.Related = append(answer.Related, list)
	}
	// The file may be gone or changed since it was indexed. Show what there is.
	if lines, err := s.engine.Source(n); err == nil {
		answer.Code = lines[:min(len(lines), maxCodeLines)]
		answer.CodeMore = len(lines) - len(answer.Code)
	}
	return answer, nil
}

func (s *server) search(r *http.Request) (any, error) {
	found := []thing{}
	if strings.TrimSpace(r.FormValue("q")) == "" {
		return found, nil
	}
	results, err := s.engine.Matches(r.Context(), r.FormValue("q"), nil, maxResults)
	if err != nil {
		return nil, err
	}
	for _, m := range results {
		found = append(found, newThing(m.Node))
	}
	return found, nil
}

// step is one call of a flow.
type step struct {
	thing
	From      string `json:"from"` // the key of the caller
	Depth     int    `json:"depth"`
	Condition string `json:"condition,omitempty"`
	Timing    string `json:"timing,omitempty"`
	Loop      bool   `json:"loop,omitempty"`
	Guess     bool   `json:"guess,omitempty"`
	Repeated  bool   `json:"repeated,omitempty"`
}

func (s *server) flow(r *http.Request) (any, error) {
	key := r.FormValue("key")
	all, more, err := s.engine.Store.Flow(r.Context(), key, flowDepth, 20*maxSteps)
	if err != nil {
		return nil, err
	}
	answer := struct {
		Steps  []step `json:"steps"`
		More   bool   `json:"more"`
		Hidden int    `json:"hidden"` // calls to code outside the folder
	}{Steps: []step{}, More: more}
	for _, f := range all {
		if f.Node == nil {
			answer.Hidden++
			continue
		}
		if len(answer.Steps) == maxSteps {
			answer.More = true
			break
		}
		one := step{thing: newThing(*f.Node), From: f.Call.Source, Depth: f.Depth, Condition: f.Call.Condition,
			Loop: f.Call.InLoop, Guess: f.Call.Certainty == store.Possible, Repeated: f.Repeated}
		if f.Call.Timing != store.Now {
			one.Timing = string(f.Call.Timing)
		}
		answer.Steps = append(answer.Steps, one)
	}
	return answer, nil
}
