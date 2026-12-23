package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/ingest"
	"github.com/dhruvsoni-2001/kadi/internal/query"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

var secret = "hunter2" + "hunter2"

// project indexes a small project.
func project(t *testing.T) *query.Engine {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"main.py":        "from app.users import find\n\ndef login(name):\n    password = \"" + secret + "\"\n    user = find(name)\n    if user: greet(user)\n\ndef greet(user): print(user)\n\nlogin('a')\n",
		"app/users.py":   "def find(name):\n    return load(name)\n\ndef load(name): pass\n",
		"app/db/old.py":  "class Table: pass\n",
		"docs/guide.md":  "# Guide\n\nSee `login` in [main.py](../main.py).\n",
		"docs/empty.txt": "",
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "graph.db"), bytes.Repeat([]byte{7}, store.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := ingest.Run(t.Context(), s, nil, root, "r"); err != nil {
		t.Fatal(err)
	}
	return &query.Engine{Store: s, Folder: root}
}

func ids(v View) []string {
	var list []string
	for _, b := range v.Bubbles {
		list = append(list, b.ID)
	}
	slices.Sort(list)
	return list
}

func lines(v View) map[string]Line {
	list := map[string]Line{}
	for _, l := range v.Lines {
		name := l.From + " > " + l.To
		l.From, l.To = "", ""
		list[name] = l
	}
	return list
}

func TestView(t *testing.T) {
	graph, err := project(t).Store.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u := newUniverse(graph)
	for _, tt := range []struct {
		name         string
		open, reveal []string
		want         []string
		lines        map[string]Line
	}{
		{"closed", nil, nil, []string{"file:main.py", "folder:app", "folder:docs"}, map[string]Line{
			"file:main.py > folder:app":  {Calls: 1, Imports: 1},
			"folder:docs > file:main.py": {Other: 2},
		}},
		{"a file open", []string{"file:main.py"}, nil, []string{"folder:app", "folder:docs", "r:main.py", "r:main.py#greet", "r:main.py#login"}, map[string]Line{
			"r:main.py > folder:app":            {Imports: 1},
			"r:main.py > r:main.py#login":       {Calls: 1, Contains: 1},
			"r:main.py > r:main.py#greet":       {Contains: 1},
			"r:main.py#login > folder:app":      {Calls: 1},
			"r:main.py#login > r:main.py#greet": {Calls: 1},
			"folder:docs > r:main.py":           {Other: 1},
			"folder:docs > r:main.py#login":     {Other: 1},
		}},
		{"a closed group hides open ones inside it", []string{"file:app/users.py", "nothing"}, nil, []string{"file:main.py", "folder:app", "folder:docs"}, nil},
		{"revealed", nil, []string{"r:app/users.py#load", "nothing"},
			[]string{"file:main.py", "folder:app/db", "folder:docs", "more:file:app/users.py", "r:app/users.py#load"}, map[string]Line{
				"more:file:app/users.py > r:app/users.py#load": {Calls: 1, Contains: 1},
				"file:main.py > more:file:app/users.py":        {Calls: 1, Imports: 1},
				"folder:docs > file:main.py":                   {Other: 2},
			}},
	} {
		v := u.view(tt.open, tt.reveal, false)
		if got := ids(v); !slices.Equal(got, tt.want) {
			t.Errorf("%s: shows %q, want %q", tt.name, got, tt.want)
		}
		if got := lines(v); tt.lines != nil && fmt.Sprint(got) != fmt.Sprint(tt.lines) {
			t.Errorf("%s: lines\n%v, want\n%v", tt.name, got, tt.lines)
		}
	}
	if got := u.view(u.start(), nil, false); len(got.Bubbles) != 5 { // every folder is open
		t.Errorf("the start shows %q", ids(got))
	}
}

// TestOtherViews checks what the layers, the sizes and the list are made of.
func TestOtherViews(t *testing.T) {
	graph, err := project(t).Store.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u := newUniverse(graph)
	if got, want := u.groups(false), []string{"folder:app", "folder:app/db", "folder:docs"}; !sameItems(got, want) {
		t.Errorf("folders %q, want %q", got, want)
	}
	if got, want := u.groups(true), []string{"folder:app", "folder:app/db", "folder:docs", "file:main.py", "file:app/users.py", "file:app/db/old.py", "file:docs/guide.md"}; !sameItems(got, want) {
		t.Errorf("groups %q, want %q", got, want)
	}

	in, ok := u.inside("folder:")
	if !ok || len(in.Bubbles) != 3 {
		t.Fatalf("the outer folder has %d things", len(in.Bubbles))
	}
	got := lines(View{Lines: in.Lines})
	if want := map[string]Line{"file:main.py > folder:app": {Calls: 1, Imports: 1}, "folder:docs > file:main.py": {Other: 2}}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("links %v, want %v", got, want)
	}
	for _, b := range in.Bubbles {
		if b.ID == "file:main.py" && (b.Length != 11 || b.Users != 2 || b.Uses != 4 || b.Items != 2) {
			t.Errorf("main.py has %d lines, %d users, %d links and %d items", b.Length, b.Users, b.Uses, b.Items)
		}
	}
	// main.py and what it defines; links to other files don't count here.
	if in, ok = u.inside("file:main.py"); !ok || len(in.Bubbles) != 3 || len(in.Lines) != 3 {
		t.Errorf("main.py has %d things and %d links", len(in.Bubbles), len(in.Lines))
	}
	if _, ok = u.inside("folder:nothing"); ok {
		t.Error("a missing folder was found")
	}

	found, total := u.list("function", "name", 2)
	if total != 4 || len(found) != 2 || found[0].Label != "find" || found[1].Label != "greet" || found[0].Parent != "file:app/users.py" {
		t.Errorf("the list has %d of %d: %v", len(found), total, found)
	}
	if found, _ = u.list("", "length", 1); found[0].ID != "file:main.py" {
		t.Errorf("the longest is %s", found[0].ID)
	}
}

func sameItems(a, b []string) bool {
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestAbout(t *testing.T) {
	for _, tt := range []struct{ kind, doc, want string }{
		{"function", "find looks\nfor a user. It is slow.", "find looks for a user"},
		{"section", "## Name\n\nAll about it.", "All about it."},
		{"function", strings.Repeat("\u00e9", 200), strings.Repeat("\u00e9", 110) + "\u2026"},
		{"function", "", ""},
	} {
		if got := about(store.Node{Kind: tt.kind, Name: "Name", Doc: tt.doc}); got != tt.want {
			t.Errorf("about %q is %q, want %q", tt.doc, got, tt.want)
		}
	}
}

// TestViewLimits opens everything in a graph that is too large to show.
func TestViewLimits(t *testing.T) {
	var graph store.Snapshot
	var open []string
	add := func(n store.Node) { graph.Nodes = append(graph.Nodes, n) }
	for folder := range 20 {
		for file := range 200 {
			name := fmt.Sprintf("d%02d/f%03d.go", folder, file)
			add(store.Node{Key: name, Kind: "file", Path: name})
			add(store.Node{Key: name + "#f", Kind: "function", QualifiedName: "f", Path: name})
			open = append(open, "file:"+name)
		}
		open = append(open, fmt.Sprintf("folder:d%02d", folder))
	}
	for i := 1; i < len(graph.Nodes); i++ {
		graph.Links = append(graph.Links, store.Link{From: i - 1, To: i, Relation: store.Calls, Count: 1})
	}
	u := newUniverse(graph)
	reveal := "d19/f199.go#f"
	v := u.view(open, []string{reveal}, false)
	if len(v.Bubbles) > maxBubbles+100 || len(v.Lines) > maxLines {
		t.Errorf("%d bubbles and %d lines", len(v.Bubbles), len(v.Lines))
	}
	if !slices.Contains(ids(v), reveal) {
		t.Error("what was asked for is missing")
	}
	items := 0
	for _, b := range v.Bubbles {
		if b.Kind == "function" {
			items++
		} else if b.Kind != "file" || b.Group {
			items += b.Items
		}
	}
	// A "more" bubble also counts the file itself.
	if items < 4000 {
		t.Errorf("the picture stands for %d functions, want all 4000", items)
	}
	if v := u.view([]string{"folder:d00"}, nil, false); len(v.Bubbles) != 19+maxChildren+1 {
		t.Errorf("a large folder shows %d bubbles", len(v.Bubbles))
	}
}

func TestServer(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	address, done := make(chan string, 1), make(chan error, 1)
	e := project(t)
	go func() { done <- Run(ctx, e, "shop", func(a string) { address <- a }) }()
	base, code, _ := strings.Cut(<-address, "#")
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("it listens on %s", base)
	}
	token := ""
	send := func(method, path, body, host string) (int, string) {
		t.Helper()
		r, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		r.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		text, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.Header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s has no content security policy", path)
		}
		return response.StatusCode, string(text)
	}
	want := func(name string, code, wantCode int, text string, parts ...string) {
		t.Helper()
		if code != wantCode {
			t.Errorf("%s: status %d, want %d: %s", name, code, wantCode, text)
		}
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("%s: %q is missing in %s", name, part, text)
			}
		}
	}

	status, text := send("GET", "", "", "")
	want("the page needs no token", status, 200, text, "<title>kadi</title>")
	for _, path := range []string{"app.js", "layout.js", "map.js", "views.js", "theme.js", "tree.js", "style.css"} {
		status, _ = send("GET", path, "", "")
		want(path, status, 200, "")
	}
	for _, path := range []string{"api/item?key=r:main.py", "api/search?q=login", "api/flow?key=r:main.py",
		"api/inside?id=folder:", "api/list", "api/impact?key=r:main.py", "api/entries"} {
		status, text = send("GET", path, "", "")
		want(path+" without a token", status, 401, text)
	}
	status, text = send("POST", "api/view", "{}", "")
	want("view without a token", status, 401, text)
	status, text = send("GET", "", "", "evil.example")
	want("another host name", status, 403, text)
	status, text = send("POST", "api/start", "wrong", "")
	want("a wrong code", status, 401, text)
	status, token = send("POST", "api/start", code, "")
	want("the code", status, 200, "")
	status, text = send("POST", "api/start", code, "")
	want("the code again", status, 401, text)

	status, text = send("POST", "api/view", "{}", "")
	want("view", status, 200, text, `"name":"shop"`, `"id":"file:app/users.py"`)
	status, text = send("POST", "api/view", `{"detail":"all"}`, "")
	want("the whole graph", status, 200, text, `"id":"r:app/users.py#load"`, `"file:docs/guide.md"`)
	status, text = send("GET", "api/inside?id=folder:app", "", "")
	want("a folder", status, 200, text, `"id":"file:app/users.py"`, `"id":"folder:app/db"`)
	status, text = send("GET", "api/inside?id=folder:nothing", "", "")
	want("a missing folder", status, 404, text)
	status, text = send("GET", "api/list?kind=function&order=uses", "", "")
	want("the list", status, 200, text, `"total":4`)
	status, text = send("GET", "api/impact?key=r:app/users.py%23load", "", "")
	want("impact", status, 200, text, `"name":"find"`, `"name":"login"`, `"distance":2`)
	status, text = send("GET", "api/entries", "", "")
	want("entries", status, 200, text, "[")
	status, text = send("POST", "api/view", "x", "")
	want("a broken request", status, 400, text)
	status, text = send("GET", "api/item?key=r:main.py%23login", "", "")
	want("item", status, 200, text, `"title":"Calls"`, `"title":"Called by"`, `"title":"Mentioned in"`, "def login(name):", "REDACTED")
	if strings.Contains(text, secret) {
		t.Error("the page shows a secret")
	}
	status, text = send("GET", "api/item?key=nothing", "", "")
	want("a missing item", status, 404, text)
	status, text = send("GET", "api/search?q=greet", "", "")
	want("search", status, 200, text, `"key":"r:main.py#greet"`)
	status, text = send("GET", "api/search?q=", "", "")
	want("an empty search", status, 200, text, "[]")
	status, text = send("GET", "api/flow?key=r:main.py", "", "")
	want("flow", status, 200, text)
	var flow struct {
		Hidden int
		Steps  []step
	}
	if err := json.Unmarshal([]byte(text), &flow); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range flow.Steps {
		order = append(order, fmt.Sprintf("%d %s %s", s.Depth, s.Name, s.Condition))
	}
	if want := []string{"1 login ", "2 find ", "3 load ", "2 greet user"}; !slices.Equal(order, want) || flow.Hidden != 1 {
		t.Errorf("flow %q with %d hidden, want %q with 1", order, flow.Hidden, want)
	}

	http.DefaultClient.CloseIdleConnections()
	stop()
	if err := <-done; err != nil {
		t.Errorf("stopping: %v", err)
	}
}
