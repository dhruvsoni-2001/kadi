// Package code reads source files with Tree-sitter and finds their functions
// and types, how they are linked, and the order in which calls run. It never
// uses a language model.
package code

import (
	"fmt"
	"path"
	"strings"
	"time"

	ts "github.com/tree-sitter/go-tree-sitter"
	clang "github.com/tree-sitter/tree-sitter-c/bindings/go"
	cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
	golang "github.com/tree-sitter/tree-sitter-go/bindings/go"
	java "github.com/tree-sitter/tree-sitter-java/bindings/go"
	javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// File is what one source file contains, before links to other files are found.
type File struct {
	Path     string
	Language string
	Lines    int

	entry   string           // "main" if it is meant to be run
	pkg     string           // Java: the package it belongs to
	vars    map[string]*expr // what variables outside functions hold
	defs    []*def
	calls   []*call
	imports []importing
	exports map[string]string // exported name to local name, where they differ
	protos  map[string]string // C and C++: comments on functions declared but not defined here
	byName  map[string]*def   // by qualified name
}

// def is a function, method, type or similar.
type def struct {
	file      *File
	qualified string // such as Server.Start
	name      string
	kind      string
	signature string
	doc       string
	start     int
	end       int
	entry     string
	owner     string           // qualified name of the class or type it belongs to
	returns   []*expr          // result types
	fields    map[string]*expr // what the fields of a class or struct hold
	bases     []*expr
	calls     int // how many calls have a position so far

	params   []string // names of the parameters, "" for patterns
	http     string   // the method of the web route it handles, such as POST
	httpPath string   // the address of that route, or for a class the start of its routes
	wrapper  *wrapper // set if it sends requests to an address its caller gives
	// returnText is the address it returns, with marks for its parameters.
	returnText string
}

func (d *def) isType() bool { return d.kind != "function" && d.kind != "method" && d.kind != "macro" }

// expr is the part of an expression that shows what a call refers to.
type expr struct {
	kind  exprKind
	name  string
	x     *expr
	index int // which result of a call
	depth int
}

type exprKind int

const (
	exprUnknown exprKind = iota // anything not listed here, such as an untyped parameter
	exprName                    // name
	exprField                   // x.name
	exprCall                    // the result of calling x
	exprValue                   // a value of type x
	exprSuper                   // the parent of class name
	exprString                  // a string; name holds its text, as jsText gives it
)

var unknown = &expr{}

// Longer chains of calls add cost but little information.
const maxExprDepth = 12

func wrap(kind exprKind, name string, x *expr) *expr {
	if x.depth >= maxExprDepth {
		return unknown
	}
	return &expr{kind: kind, name: name, x: x, depth: x.depth + 1}
}

// call is one place where something is called.
type call struct {
	from      *def // nil for code outside functions
	fun       *expr
	text      string // as written
	seq       int
	line      int
	column    int
	condition string
	inLoop    bool
	timing    store.Timing
	reference bool // a function passed as an argument, so not called here
	implicit  bool // C++: a constructor run by a declaration such as Circle c(2)

	urls        []string // the strings passed, by position, as jsText gives them
	httpMethod  string   // given as {method: "POST"}
	routeMethod string   // set if this adds a web route, as app.get("/path", handler) does
	routePath   string
	route       bool // the function passed handles a web route
}

type importing struct {
	module string // as written
	name   string // "" for the whole module, "*" for every name in it
	alias  string // the local name; "" if it adds none
	line   int
	export bool // passed on to files that import this one
}

// Language returns the language of a file that Parse can read, or "".
func Language(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".go":
		return "go"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".ts", ".mts", ".cts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".py":
		return "python"
	case ".c", ".h":
		return "c" // Parse looks inside a .h file for C++
	case ".cc", ".cpp", ".cxx", ".c++", ".hh", ".hpp", ".hxx", ".h++", ".ipp", ".inl", ".tpp":
		return "cpp"
	case ".prisma":
		return "prisma"
	case ".java":
		return "java"
	}
	return ""
}

// timeLimit stops the parser for one file. Some broken code makes Tree-sitter
// run forever. Normal files take far less than a second.
var timeLimit = 10 * time.Second

// chunkSize is how much text Tree-sitter gets at a time. It copies every chunk.
const chunkSize = 16 << 10

// Parse reads one file. Files with syntax errors give partial results.
func Parse(name, source string) (*File, error) {
	f := &File{
		Path: name, Language: Language(name), Lines: strings.Count(source, "\n") + 1,
		exports: map[string]string{}, byName: map[string]*def{},
	}
	if f.Language == "prisma" {
		parsePrisma(f, source)
		return f, nil
	}
	if f.Language == "c" && strings.EqualFold(path.Ext(name), ".h") && cppHeader.MatchString(source) {
		f.Language = "cpp"
	}
	var language *ts.Language
	switch f.Language {
	case "go":
		language = ts.NewLanguage(golang.Language())
	case "javascript":
		language = ts.NewLanguage(javascript.Language())
	case "typescript":
		language = ts.NewLanguage(typescript.LanguageTypescript())
	case "tsx":
		language = ts.NewLanguage(typescript.LanguageTSX())
	case "python":
		language = ts.NewLanguage(python.Language())
	case "c":
		language = ts.NewLanguage(clang.Language())
	case "cpp":
		language = ts.NewLanguage(cpp.Language())
	case "java":
		language = ts.NewLanguage(java.Language())
	default:
		return nil, fmt.Errorf("parse %s: unknown language", name)
	}
	parser := ts.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(language); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	text := []byte(source)
	stop := time.Now().Add(timeLimit)
	tree := parser.ParseWithOptions(func(i int, _ ts.Point) []byte {
		i = min(i, len(text))
		return text[i:min(i+chunkSize, len(text))]
	}, nil, &ts.ParseOptions{ProgressCallback: func(ts.ParseState) bool { return time.Now().After(stop) }})
	if tree == nil {
		return nil, fmt.Errorf("parse %s: took longer than %v", name, timeLimit)
	}
	defer tree.Close()
	w := &walker{file: f, source: text, deferred: map[*def][]*call{}}
	w.start(tree.RootNode())
	if strings.HasPrefix(source, "#!") || f.Language == "python" && pythonMain.MatchString(source) {
		f.entry = "main"
	}
	return f, nil
}
