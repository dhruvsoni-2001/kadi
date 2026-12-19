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
	maxListed    = 300
	impactDepth  = 4
	maxImpact    = 400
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
	s := NewServer(listener.Addr().String())
	s.Show(e, name)
	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	ready(s.Address())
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

// Server answers the page. It shows one graph at a time.
type Server struct {
	host   string
	token  string
	styles string
	routes *http.ServeMux

	using  sync.RWMutex // held while a request reads the graph
	engine *query.Engine
	name   string

	mu       sync.Mutex
	code     string // swapped once for the token; then empty
	universe *universe
}

// NewServer returns a Server that answers requests for host only.
func NewServer(host string) *Server {
	s := &Server{host: host, token: rand.Text(), styles: "'self'", code: rand.Text(), routes: http.NewServeMux()}
	page, err := fs.Sub(files, "page")
	if err != nil {
		panic(err) // the name is fixed and valid
	}
	s.routes.Handle("GET /", http.FileServerFS(page))
	s.routes.HandleFunc("POST /api/start", s.start)
	for pattern, handle := range map[string]func(*http.Request) (any, error){
		"POST /api/view": s.view, "GET /api/item": s.item, "GET /api/search": s.search, "GET /api/flow": s.flow,
		"GET /api/inside": s.inside, "GET /api/list": s.list, "GET /api/impact": s.impact, "GET /api/entries": s.entries,
	} {
		s.Handle(pattern, func(r *http.Request) (any, error) {
			s.using.RLock()
			defer s.using.RUnlock()
			if s.engine == nil {
				return nil, fmt.Errorf("%w: open a folder first", ErrRequest)
			}
			return handle(r)
		})
	}
	return s
}

// Address returns the address to open. It works once.
func (s *Server) Address() string { return "http://" + s.host + "/#" + s.code }

// Show changes the graph. It returns the one before, which is no longer used.
func (s *Server) Show(e *query.Engine, name string) *query.Engine {
	s.using.Lock()
	defer s.using.Unlock()
	old := s.engine
	s.engine, s.name, s.universe = e, name, nil
	return old
}

// Handle adds a request for data. It needs the token, like all others, and
// sends what handle returns as JSON.
func (s *Server) Handle(pattern string, handle func(*http.Request) (any, error)) {
	s.routes.HandleFunc(pattern, s.private(handle))
}

// AllowInlineStyles is for the terminal in the desktop app, which writes its
// own styles. Scripts stay limited to the files of the page.
func (s *Server) AllowInlineStyles() { s.styles = "'self' 'unsafe-inline'" }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src "+s.styles+"; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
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
func (s *Server) private(handle func(*http.Request) (any, error)) http.HandlerFunc {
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
		case errors.Is(err, ErrRequest):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case err != nil:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(answer) // an error means that the page is gone
		}
	}
}

// ErrRequest marks a problem with the request, not with kadi.
var ErrRequest = errors.New("this can't be done")

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) view(r *http.Request) (any, error) {
	var ask struct {
		Open   []string `json:"open"` // null: choose for me
		Reveal []string `json:"reveal"`
		Detail string   `json:"detail"` // "folders", "files" or "all": open these too
		Whole  bool     `json:"whole"`  // keep showing as much as with "all"
		Fresh  bool     `json:"fresh"`  // read the graph again
	}
	if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
		return nil, ErrRequest
	}
	u, err := s.whole(r.Context(), ask.Fresh)
	if err != nil {
		return nil, err
	}
	switch {
	case ask.Detail == "files" || ask.Detail == "all":
		ask.Open = append(ask.Open, u.groups(ask.Detail == "all")...)
	case ask.Open == nil:
		ask.Open = u.start()
	}
	return struct {
		Name  string `json:"name"`
		Items int    `json:"items"` // in the whole graph
		View
	}{s.name, u.places[0].bubble.Items, u.view(ask.Open, ask.Reveal, ask.Whole || ask.Detail == "all")}, nil
}

// whole returns the graph as a tree of folders. It is read once, or again with
// fresh, and not changed after that.
func (s *Server) whole(ctx context.Context, fresh bool) (*universe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.universe == nil || fresh {
		graph, err := s.engine.Store.Snapshot(ctx)
		if err != nil {
			return nil, err
		}
		s.universe = newUniverse(graph)
	}
	return s.universe, nil
}

func (s *Server) inside(r *http.Request) (any, error) {
	u, err := s.whole(r.Context(), false)
	if err != nil {
		return nil, err
	}
	in, ok := u.inside(r.FormValue("id"))
	if !ok {
		return nil, store.ErrNotFound
	}
	return in, nil
}

func (s *Server) list(r *http.Request) (any, error) {
	u, err := s.whole(r.Context(), false)
	if err != nil {
		return nil, err
	}
	found, total := u.list(r.FormValue("kind"), r.FormValue("order"), maxListed)
	return struct {
		Items []Bubble `json:"items"`
		Total int      `json:"total"`
	}{found, total}, nil
}

// impact returns what uses a node, directly or through others: what could break
// if it changes.
func (s *Server) impact(r *http.Request) (any, error) {
	found, more, err := s.engine.Store.Reach(r.Context(), r.FormValue("key"), store.In, impactDepth, maxImpact,
		store.Calls, store.Imports, "EXTENDS", "MENTIONS", "REFERENCES", "STORED_IN")
	if err != nil {
		return nil, err
	}
	type reached struct {
		thing
		Distance int `json:"distance"`
	}
	answer := struct {
		Items []reached `json:"items"`
		More  bool      `json:"more"`
	}{Items: []reached{}, More: more}
	for _, f := range found {
		answer.Items = append(answer.Items, reached{newThing(f.Node), f.Distance})
	}
	return answer, nil
}

// entries returns where programs start.
func (s *Server) entries(r *http.Request) (any, error) {
	nodes, err := s.engine.Store.EntryPoints(r.Context(), "")
	if err != nil {
		return nil, err
	}
	found := []thing{}
	for _, n := range nodes[:min(len(nodes), maxListed)] {
		found = append(found, newThing(n))
	}
	return found, nil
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

func (s *Server) item(r *http.Request) (any, error) {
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
		{"Stored in", store.Out, "STORED_IN"}, {"Holds", store.In, "STORED_IN"},
		{"References", store.Out, "REFERENCES"}, {"Referenced by", store.In, "REFERENCES"},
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

func (s *Server) search(r *http.Request) (any, error) {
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

func (s *Server) flow(r *http.Request) (any, error) {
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
