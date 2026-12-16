package code

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// link parses sources, given by path, and returns the graphs by path.
func link(t *testing.T, sources map[string]string) map[string]store.FileGraph {
	t.Helper()
	var files []*File
	modules := map[string]string{}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range sources {
			if !yield(n) {
				return
			}
		}
	}) {
		if name == "go.mod" {
			modules["."] = sources[name]
			continue
		}
		f, err := Parse(name, sources[name])
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	graphs := map[string]store.FileGraph{}
	for _, g := range Link("r", files, modules) {
		graphs[g.File.Path] = g
	}
	return graphs
}

// calls describes the calls made by source, in the order they run.
func calls(g store.FileGraph, source string) []string {
	edges := slices.Clone(g.Edges)
	slices.SortStableFunc(edges, func(a, b store.Edge) int { return cmp.Compare(a.Seq, b.Seq) })
	var list []string
	for _, e := range edges {
		if e.Source != source || e.Relation != store.Calls {
			continue
		}
		s := strings.TrimPrefix(e.Target, "r:")
		if e.Timing != store.Now {
			s += " " + string(e.Timing)
		}
		if e.InLoop {
			s += " loop"
		}
		if e.Condition != "" {
			s += " if " + e.Condition
		}
		if e.Certainty != store.Certain {
			s += " " + string(e.Certainty)
		}
		list = append(list, s)
	}
	return list
}

func TestCallsInRunningOrder(t *testing.T) {
	for _, tt := range []struct {
		name    string
		sources map[string]string
		source  string
		want    []string
	}{
		{"go order", map[string]string{"a.go": `package a
func f() {
	defer last()
	defer arg(now())
	outer(inner())
	go side()
	if ready() && also() { yes() } else { no() }
	for i := start(); i < end(); i = step(i) { body() }
	for _, x := range items() { body() }
	switch pick() { case 1: one(); default: other() }
	run(func() { later() })
	func() { atOnce() }()
	_ = len("x")
}
func last() {}`}, "r:a.go#f", []string{
			"now", "inner", "outer", "side concurrent", "ready", "also if ready()",
			"yes if ready() && also()", "no if not (ready() && also())",
			"start", "end loop", "body loop", "step loop", "items", "body loop",
			"pick", "one if case 1", "other if no other case matches",
			"later callback", "run", "atOnce", "arg deferred", "a.go#last deferred",
		}},
		{"go types and packages", map[string]string{
			"go.mod":      "example.com/app",
			"main.go":     "package main\nimport \"example.com/app/db\"\nimport \"fmt\"\nfunc main() {\n\ts, err := db.Open()\n\ts.Query()\n\ts.conn.Ping()\n\terr.Error()\n\tfmt.Println()\n\tvar t db.Store\n\tt.Query()\n}",
			"db/store.go": "package db\ntype Store struct { conn *Conn; Base }\nfunc Open() (*Store, error) { return nil, nil }",
			"db/query.go": "package db\ntype Conn struct{}\nfunc (c *Conn) Ping() {}\ntype Base struct{}\nfunc (Base) Deep() {}\nfunc (s *Store) Query() { s.conn.Ping(); s.Deep(); Open() }",
		}, "r:main.go#main", []string{
			"db/store.go#Open", "db/query.go#Store.Query", "db/query.go#Conn.Ping", "error.Error", "fmt.Println", "db/query.go#Store.Query",
		}},
		{"go methods in another file", map[string]string{
			"a.go": "package a\ntype Store struct { conn *Conn; Base }",
			"b.go": "package a\ntype Conn struct{}\nfunc (c *Conn) Ping() {}\ntype Base struct{}\nfunc (Base) Deep() {}\nfunc (s *Store) Query() { s.conn.Ping(); s.Deep() }",
		}, "r:b.go#Store.Query", []string{"b.go#Conn.Ping", "b.go#Base.Deep"}},
		{"a local name hides a function", map[string]string{"a.go": "package a\nfunc valid() {}\nfunc f(valid func()) { valid() }"},
			"r:a.go#f", []string{"valid"}},
		{"only method with this name", map[string]string{"a.go": "package a\ntype T struct{}\nfunc (T) Reindex() {}\nfunc (T) Close() {}\nfunc f(list []T) { for _, x := range list { x.Reindex(); x.Close() } }"},
			"r:a.go#f", []string{"a.go#T.Reindex loop possible", "x.Close loop"}},

		{"typescript classes and imports", map[string]string{
			"src/app.ts":        "import { Api as A } from './api/index.js'\nimport * as util from '@/util'\nclass App {\n  private api = new A()\n  async run(x: number) { const r = await this.api.load(); r.show(); util.log(r); x > 1 ? this.a() : this.b(); x ?? util.log() }\n  a = () => {}\n  b() {}\n}",
			"src/api/index.ts":  "export { Api } from './client'",
			"src/api/client.ts": "import { Page } from '../page'\nexport class Api extends Base { async load(): Promise<Page> { return super.find() } }\nclass Base { find() {} }",
			"src/page.ts":       "export class Page { show() {} }",
			"src/util.ts":       "export const log = (x) => console.log(x)",
		}, "r:src/app.ts#App.run", []string{
			"src/api/client.ts#Api.load", "src/page.ts#Page.show", "src/util.ts#log",
			"src/app.ts#App.a if x > 1", "src/app.ts#App.b if not (x > 1)", "src/util.ts#log if x is missing",
		}},
		{"super", map[string]string{"a.js": "class A { m() {} }\nclass B extends A { n() { super.m(); this.m() } }"},
			"r:a.js#B.n", []string{"a.js#A.m", "a.js#A.m"}},
		{"commonjs and default exports", map[string]string{
			"a.js": "const b = require('./b')\nconst { c: d } = require('./c')\nimport e from './e'\nfunction f() { b.one(); d(); e(); new Date() }",
			"b.js": "exports.one = function () {}", "c.js": "function c() {}\nmodule.exports = { c }", "e.js": "export default function () {}",
		}, "r:a.js#f", []string{"b.js#one", "c.js#c", "e.js#default", "Date"}},
		{"react and callbacks", map[string]string{"a.jsx": "function Item() {}\nfunction List() { useEffect(() => { load() }); return <div><Item/></div> }\nfunction load() {}\nfunction g() { button.on('x', load) }"},
			"r:a.jsx#List", []string{"a.jsx#load callback", "useEffect", "a.jsx#Item"}},

		{"python", map[string]string{
			"app/main.py":     "from .db import Store, connect as c\nfrom app import tools\nimport app.tools as t2\nimport app.tools\n\ndef run(flag, s: Store):\n    \"\"\"Starts it.\"\"\"\n    x = Store()\n    x.save()\n    s.conn.ping()\n    if flag: c()\n    elif other(): tools.a()\n    else: t2.a()\n    app.tools.a()\n    [tools.b(i) for i in tools.a()]\n    try: pass\n    except E: c()\n",
			"app/__init__.py": "", "app/tools.py": "def a(): pass\ndef b(i): pass\n",
			"app/db.py": "class Conn:\n    def ping(self): pass\nclass Base:\n    def save(self): pass\nclass Store(Base):\n    def __init__(self):\n        self.conn = Conn()\n    def more(self):\n        super().save()\ndef connect(): pass\n",
		}, "r:app/main.py#run", []string{
			"app/db.py#Store.__init__", "app/db.py#Base.save", "app/db.py#Conn.ping", "app/db.py#connect if flag",
			"other if not (flag)", "app/tools.py#a if not (flag) and other()", "app/tools.py#a if not (flag) and not (other())",
			"app/tools.py#a", "app/tools.py#a", "app/tools.py#b loop", "app/db.py#connect if an error is caught",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graphs := link(t, tt.sources)
			name, _, _ := strings.Cut(strings.TrimPrefix(tt.source, "r:"), "#")
			got := calls(graphs[name], tt.source)
			if !slices.Equal(got, tt.want) {
				t.Errorf("\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(tt.want, "\n     "))
			}
		})
	}
}

func TestNodes(t *testing.T) {
	graphs := link(t, map[string]string{
		"main.go":   "package main\n\n// Server answers\n// requests.\ntype Server struct{}\n\nfunc main() {}\n\nfunc init() {}\nfunc init() {}\n",
		"a_test.go": "package main\nfunc TestA(t *testing.T) {}\nfunc helper() {}",
		"r.js":      "import { show } from './h'\napp.get('/x', show)",
		"h.js":      "export function show(a, b) {}",
		"r.py":      "@app.get('/x')\ndef index():\n    '''Home page.'''\n\nif __name__ == \"__main__\":\n    index()\n",
	})
	for _, want := range []string{
		"main.go#Server struct 5-5  type Server struct | Server answers\nrequests.",
		"main.go#main function 7-7 main func main() | ",
		"main.go#init function 9-9 init func init() | ",
		"main.go#init~2 function 10-10 init func init() | ",
		"a_test.go#TestA function 2-2 test func TestA(t *testing.T) | ",
		"a_test.go#helper function 3-3  func helper() | ",
		"h.js#show function 1-1 route function show(a, b) | ",
		"r.py#index function 2-3 route def index() | Home page.",
		"r.py file 1-7 main r.py | ",
	} {
		name, _, _ := strings.Cut(want, " ")
		name, _, _ = strings.Cut(name, "#")
		var got []string
		for _, n := range graphs[name].Nodes {
			got = append(got, fmt.Sprintf("%s %s %d-%d %s %s | %s", strings.TrimPrefix(n.Key, "r:"), n.Kind, n.StartLine, n.EndLine, n.Entry, n.Signature, n.Doc))
		}
		if !slices.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
}

func TestImportsAreInOrder(t *testing.T) {
	graphs := link(t, map[string]string{
		"a.ts": "import './c'\nimport x from 'library'\nimport { b } from './b'\nimport './c'", "b.ts": "", "c.ts": "",
	})
	var got []string
	for _, e := range graphs["a.ts"].Edges {
		if e.Relation == store.Imports {
			got = append(got, e.Target)
		}
	}
	if want := []string{"r:c.ts", "r:b.ts"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Code can refer to itself in ways that never end.
func TestCirclesEnd(t *testing.T) {
	link(t, map[string]string{
		"a.ts": "export * from './b'\nexport const x = x.y.z()\nclass A extends A {}\nnew A().nothing()\nmissing()",
		"b.ts": "export * from './a'\nimport { gone } from './a'\ngone()",
		"a.go": "package a\nvar v = w()\nvar w = v()\ntype T struct { U }\ntype U struct { T }\nfunc f() { v.g(); T{}.g() }",
		"a.py": "from b import *\nclass C(C): pass\nC().gone()", "b.py": "from a import *\nunknown()",
	})
}

func TestEndlessParsingIsStopped(t *testing.T) {
	setTimeLimit(t, 200*time.Millisecond)
	if _, err := Parse("a.tsx", "(000lass{a=(=>d}"); err == nil {
		t.Log("Tree-sitter no longer hangs on this code")
	}
}

func setTimeLimit(t testing.TB, limit time.Duration) {
	old := timeLimit
	timeLimit = limit
	t.Cleanup(func() { timeLimit = old })
}

func FuzzParse(f *testing.F) {
	setTimeLimit(f, 100*time.Millisecond)
	f.Add("a.go", "package a\nfunc f() { defer g(h()) }")
	f.Add("a.tsx", "export default class { a = () => <B c={d()}/> }")
	f.Add("a.js", "const {a, b: {c}} = require('x'); for (const x of y()) z(x)")
	f.Add("a.py", "class A(B):\n  def f(self, *a, b=c()): return [x for x in y() if z(x)]")
	f.Fuzz(func(t *testing.T, name, source string) {
		if Language(name) == "" {
			name = "a.ts"
		}
		start := time.Now()
		defer func() {
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %v", took)
			}
		}()
		file, err := Parse(name, strings.ToValidUTF8(source, ""))
		if err != nil {
			return // took too long, which is handled
		}
		keys := map[string]bool{}
		g := Link("r", []*File{file}, nil)[0]
		for _, n := range g.Nodes {
			if keys[n.Key] {
				t.Fatalf("two nodes have the key %q", n.Key)
			}
			keys[n.Key] = true
		}
		for _, e := range g.Edges {
			if !keys[e.Source] {
				t.Fatalf("an edge starts at %q, which is not a node", e.Source)
			}
		}
	})
}
