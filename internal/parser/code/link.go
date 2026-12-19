package code

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Relations that only this package adds.
const (
	Defines store.Relation = "DEFINES" // from a file or class to what is in it
	Extends store.Relation = "EXTENDS"
)

const levelCalls = 2 // functions, types and calls were extracted

// FileKey returns the key of the node for a whole file.
func FileKey(repo, name string) string { return repo + ":" + name }

func defKey(repo string, d *def) string { return FileKey(repo, d.file.Path) + "#" + d.qualified }

// maxSteps limits the work to resolve one call, as code can refer to itself.
const maxSteps = 2000

type linker struct {
	repo    string
	files   map[string]*File
	modules []goModule
	// packages holds the functions, types and methods of each Go folder by
	// qualified name. Those in test files are separate.
	packages map[string]map[string]*def
	folders  map[string][]*File         // Go files by folder, without tests
	methods  map[string]map[string]*def // by language and name; nil if there are several
	steps    int

	// C and C++ share one space of names across files, so they are found by
	// qualified name, such as area or Circle.area.
	cdefs    map[string][]*def
	cfiles   map[string][]*File // by base name, for #include
	includes map[*File][]*File  // what each file includes, worked out once

	javaPkgs  map[string][]*File // Java files by package
	routes    []*route
	models    map[string]*def // Prisma models, by the name the client gives them
	databases []*def
}

type goModule struct{ name, dir string }

// Link finds what every call and import refers to, and returns one graph for
// each file. goModules holds the module name of each folder with a go.mod file.
func Link(repo string, files []*File, goModules map[string]string) []store.FileGraph {
	l := &linker{
		repo: repo, files: map[string]*File{}, packages: map[string]map[string]*def{},
		folders: map[string][]*File{}, methods: map[string]map[string]*def{},
		cdefs: map[string][]*def{}, cfiles: map[string][]*File{}, includes: map[*File][]*File{},
		models: map[string]*def{}, javaPkgs: map[string][]*File{},
	}
	for dir, name := range goModules {
		l.modules = append(l.modules, goModule{name, dir})
	}
	// The longest name first, because modules can be nested.
	slices.SortFunc(l.modules, func(a, b goModule) int {
		return cmp.Or(cmp.Compare(len(b.name), len(a.name)), cmp.Compare(a.dir, b.dir))
	})
	for _, f := range files {
		l.add(f)
	}
	l.cDocs()
	l.findRoutes(files)
	l.findWrappers(files)
	graphs := make([]store.FileGraph, len(files))
	for i, f := range files {
		graphs[i] = l.graph(f)
	}
	// A route handler may be in another file than the route.
	routes := map[string]bool{}
	for _, f := range files {
		for _, c := range f.calls {
			if c.route {
				if d := l.function(f, c); d != nil {
					routes[defKey(repo, d)] = true
				}
			}
		}
	}
	for _, g := range graphs {
		for i := range g.Nodes {
			if n := &g.Nodes[i]; n.Entry == "" && routes[n.Key] {
				n.Entry = "route"
			}
		}
	}
	return graphs
}

func (l *linker) add(f *File) {
	l.files[f.Path] = f
	test := strings.HasSuffix(f.Path, "_test.go")
	if f.Language == "go" {
		dir := path.Dir(f.Path)
		if !test {
			l.folders[dir] = append(l.folders[dir], f)
		} else {
			dir += " test"
		}
		if l.packages[dir] == nil {
			l.packages[dir] = map[string]*def{}
		}
		for _, d := range f.defs {
			if l.packages[dir][d.qualified] == nil {
				l.packages[dir][d.qualified] = d
			}
		}
	}
	group := languageGroup(f)
	if group == "prisma" {
		l.addPrisma(f)
	}
	if group == "java" {
		l.javaPkgs[f.pkg] = append(l.javaPkgs[f.pkg], f)
	}
	if group == "c" {
		l.cfiles[path.Base(f.Path)] = append(l.cfiles[path.Base(f.Path)], f)
		for _, d := range f.defs {
			if !strings.Contains(d.qualified, "~") {
				l.cdefs[d.qualified] = append(l.cdefs[d.qualified], d)
			}
		}
	}
	if l.methods[group] == nil {
		l.methods[group] = map[string]*def{}
	}
	for _, d := range f.defs {
		if d.kind != "method" || test {
			continue
		}
		if _, ok := l.methods[group][d.name]; ok {
			l.methods[group][d.name] = nil
		} else {
			l.methods[group][d.name] = d
		}
	}
}

func languageGroup(f *File) string {
	switch f.Language {
	case "typescript", "tsx":
		return "javascript"
	case "cpp":
		return "c"
	}
	return f.Language
}

func (l *linker) graph(f *File) store.FileGraph {
	fileKey := FileKey(l.repo, f.Path)
	g := store.FileGraph{
		File: store.File{Repo: l.repo, Path: f.Path, Language: f.Language, Level: levelCalls},
		Nodes: []store.Node{{
			Key: fileKey, Kind: "file", Name: path.Base(f.Path), QualifiedName: f.Path, Signature: f.Path,
			StartLine: 1, EndLine: f.Lines, Entry: f.entry,
		}},
	}
	seq := map[string]int{}
	add := func(source string, relation store.Relation, target string, e store.Edge) {
		if e.Seq == 0 {
			seq[source+string(relation)]++
			e.Seq = seq[source+string(relation)]
		}
		e.Source, e.Relation, e.Target = source, relation, target
		g.Edges = append(g.Edges, e)
	}

	seen := map[string]bool{fileKey: true}
	for _, i := range f.imports {
		for _, target := range l.imported(f, i) {
			if key := FileKey(l.repo, target.Path); !seen[key] {
				seen[key] = true
				add(fileKey, store.Imports, key, store.Edge{Line: i.line})
			}
		}
	}
	for _, d := range f.defs {
		key := defKey(l.repo, d)
		g.Nodes = append(g.Nodes, store.Node{
			Key: key, Kind: d.kind, Name: d.name, QualifiedName: d.qualified, Signature: d.signature, Doc: d.doc,
			StartLine: d.start, EndLine: d.end, Entry: d.entry,
		})
		owner := fileKey
		if class := f.byName[d.owner]; class != nil {
			owner = defKey(l.repo, class)
		}
		add(owner, Defines, key, store.Edge{Line: d.start})
		for _, b := range d.bases {
			l.steps = 0
			if base := l.eval(f, nil, b); base.kind == isDef && base.def != d {
				add(key, Extends, defKey(l.repo, base.def), store.Edge{Line: d.start})
			}
		}
	}
	l.routeGraph(f, &g, add)
	if f.Language == "prisma" {
		l.prismaGraph(f, add)
	}
	for _, c := range f.calls {
		source := fileKey
		if c.from != nil {
			source = defKey(l.repo, c.from)
		}
		edge := store.Edge{
			Seq: c.seq, Line: c.line, Column: c.column, Condition: c.condition, InLoop: c.inLoop, Timing: c.timing,
		}
		target, certainty, method := l.target(f, c)
		routes := l.requestEdges(f, c)
		// A request through fetch goes to the route instead. One through a
		// function in the repository goes to both.
		if target != "" && (len(routes) == 0 || method != "external") {
			edge.Certainty, edge.Method = certainty, method
			add(source, store.Calls, target, edge)
		}
		for _, key := range routes {
			edge.Certainty, edge.Method = store.Possible, "same address"
			add(source, store.Calls, key, edge)
		}
	}
	return g
}

// target returns the key of what c calls, or its text if that is not in the
// repository. It returns "" if c is not a call after all.
func (l *linker) target(f *File, c *call) (string, store.Certainty, string) {
	if c.implicit { // only worth showing for classes in the repository
		if v := l.eval(f, c.from, c.fun); v.kind != isDef || !v.def.isType() {
			return "", "", ""
		}
	}
	if c.reference {
		if d := l.function(f, c); d != nil {
			return defKey(l.repo, d), store.Possible, "passed as an argument"
		}
		return "", "", ""
	}
	l.steps = 0
	v := l.eval(f, c.from, c.fun)
	if v.kind != isDef {
		if d, certainty := l.prismaModel(c, v); d != nil {
			return defKey(l.repo, d), certainty, "prisma"
		}
	}
	switch v.kind {
	case isDef:
		d := v.def
		if d.isType() {
			if f.Language == "go" {
				return "", "", "" // a conversion
			}
			if g := languageGroup(f); g == "c" || g == "java" { // a constructor has the name of its class
				if m := l.member(value{kind: isInstance, def: d}, d.name); m.kind == isDef {
					d = m.def
				}
			}
			for _, constructor := range []string{"constructor", "__init__"} {
				if m := l.member(value{kind: isInstance, def: d}, constructor); m.kind == isDef {
					d = m.def
					break
				}
			}
		}
		if v.guess {
			return defKey(l.repo, d), store.Possible, "only one with this name"
		}
		return defKey(l.repo, d), store.Certain, "syntax"
	case isExternal:
		// In C++, a method can call another of its class without this->, such
		// as a virtual one that only a subclass defines.
		if c.fun.kind != exprName || languageGroup(f) != "c" || c.from == nil || c.from.owner == "" {
			return v.name, store.Certain, "external"
		}
		if d := l.onlyMethod(f, c); d != nil {
			return defKey(l.repo, d), store.Possible, "only method with this name"
		}
		return v.name, store.Certain, "external"
	case isUnknown:
		if c.fun.kind == exprField {
			if d := l.onlyMethod(f, c); d != nil {
				return defKey(l.repo, d), store.Possible, "only method with this name"
			}
		}
	}
	return cmp.Or(c.text, "(unknown)"), store.Certain, "unresolved"
}

// onlyMethod returns the one method in the repository with the name c calls.
func (l *linker) onlyMethod(f *File, c *call) *def {
	if commonMethods[strings.ToLower(c.fun.name)] || len(c.fun.name) <= 3 {
		return nil
	}
	return l.methods[languageGroup(f)][c.fun.name]
}

func (l *linker) function(f *File, c *call) *def {
	l.steps = 0
	if v := l.eval(f, c.from, c.fun); v.kind == isDef && !v.def.isType() {
		return v.def
	}
	return nil
}

// commonMethods are names that the language or its libraries use as well, so
// that one match in the repository says little.
var commonMethods = map[string]bool{
	"close": true, "error": true, "string": true, "read": true, "write": true, "open": true, "name": true, "type": true,
	"next": true, "done": true, "lock": true, "unlock": true, "send": true, "start": true, "stop": true, "wait": true,
	"init": true, "load": true, "save": true, "update": true, "delete": true, "remove": true, "create": true, "insert": true,
	"push": true, "append": true, "extend": true, "filter": true, "find": true, "foreach": true, "reduce": true, "sort": true,
	"slice": true, "splice": true, "join": true, "split": true, "replace": true, "match": true, "test": true, "exec": true,
	"then": true, "catch": true, "finally": true, "keys": true, "values": true, "items": true, "entries": true, "clear": true,
	"copy": true, "execute": true, "query": true, "commit": true, "fetch": true, "format": true, "encode": true, "decode": true,
	"strip": true, "lower": true, "upper": true, "trim": true, "includes": true, "indexof": true, "concat": true, "flush": true,
	"emit": true, "listen": true, "connect": true, "render": true, "parse": true, "tostring": true, "size": true, "reset": true,
	"reader": true, "writer": true, "bytes": true, "index": true, "count": true, "exists": true, "apply": true, "bind": true,
}

// value is what an expression turns out to be.
type value struct {
	kind  valueKind
	def   *def
	files []*File
	name  string
	guess bool // found only by its name, in a file that this one does not include
}

type valueKind int

const (
	isUnknown  valueKind = iota
	isMissing            // the type is known, but it has no such member here
	isExternal           // from a library; name says which
	isDef                // a function or type itself
	isInstance           // a value of type def
	isModule             // files
)

func (l *linker) eval(f *File, from *def, e *expr) value {
	if l.steps++; l.steps > maxSteps {
		return value{}
	}
	switch e.kind {
	case exprName:
		return l.lookup(f, from, e.name)
	case exprField:
		if f.Language == "python" { // import a.b, used as a.b.name
			if name := dotted(e.x); strings.Contains(name, ".") {
				for _, i := range f.imports {
					if i.alias == name {
						return l.member(l.importedValue(f, i), e.name)
					}
				}
			}
		}
		base := l.eval(f, from, e.x)
		if languageGroup(f) == "c" && base.kind == isExternal && e.x.kind == exprName && e.x.name != "std" && f.vars[e.x.name] == nil {
			// a::name, where a is a namespace
			if v := l.cFind(f, e.name, false); v.kind == isDef {
				return v
			}
		}
		return l.member(base, e.name)
	case exprValue:
		switch v := l.eval(f, from, e.x); {
		case v.kind == isDef && v.def.isType():
			return value{kind: isInstance, def: v.def}
		case v.kind == isExternal:
			return v
		}
	case exprCall:
		v := l.eval(f, from, e.x)
		switch {
		case v.kind == isExternal:
			return value{kind: isExternal, name: v.name + "()"}
		case v.kind != isDef:
		case v.def.isType():
			return value{kind: isInstance, def: v.def}
		case e.index < len(v.def.returns):
			return l.eval(v.def.file, v.def, v.def.returns[e.index])
		}
	case exprSuper:
		if class := f.byName[e.name]; class != nil {
			for _, b := range class.bases {
				if v := l.eval(f, nil, b); v.kind == isDef {
					return value{kind: isInstance, def: v.def}
				}
			}
		}
		return value{kind: isMissing}
	}
	return value{}
}

func dotted(e *expr) string {
	switch e.kind {
	case exprName:
		return e.name
	case exprField:
		if x := dotted(e.x); x != "" {
			return x + "." + e.name
		}
	}
	return ""
}

// lookup finds a name that is not a local variable.
func (l *linker) lookup(f *File, from *def, name string) value {
	if l.steps++; l.steps > maxSteps {
		return value{}
	}
	if from != nil { // functions inside functions
		for scope := from.qualified; scope != ""; scope, _, _ = cutLast(scope, ".") {
			if around := f.byName[scope]; around != nil && !around.isType() {
				if d := f.byName[scope+"."+name]; d != nil {
					return value{kind: isDef, def: d}
				}
			}
			if !strings.Contains(scope, ".") {
				break
			}
		}
	}
	if languageGroup(f) == "c" && from != nil && from.owner != "" && name != from.owner { // a member of the class, used without this->
		if class := l.cFind(f, from.owner, true); class.kind == isDef {
			if v := l.inType(class.def, name); v.kind == isDef || v.kind == isInstance {
				return v
			}
		}
	}
	if languageGroup(f) == "java" && from != nil {
		// A member of the class or of a class around it, used without this.
		for owner := from.owner; owner != ""; owner, _, _ = cutLast(owner, ".") {
			if class := f.byName[owner]; class != nil && class.isType() && name != class.name {
				if v := l.inType(class, name); v.kind == isDef || v.kind == isInstance {
					return v
				}
			}
			if !strings.Contains(owner, ".") {
				break
			}
		}
	}
	if d := f.byName[name]; d != nil {
		return value{kind: isDef, def: d}
	}
	if f.Language == "go" {
		if v := l.inPackage(path.Dir(f.Path), name, strings.HasSuffix(f.Path, "_test.go")); v.kind != isMissing {
			return v
		}
	}
	if f.Language == "java" { // classes of the same package need no import
		for _, m := range l.javaPkgs[f.pkg] {
			if d := m.byName[name]; d != nil && m != f && d.owner == "" {
				return value{kind: isDef, def: d}
			}
		}
	}
	for _, i := range f.imports {
		if i.alias == name && !i.export {
			return l.importedValue(f, i)
		}
	}
	for _, i := range f.imports {
		if i.name == "*" && !i.export {
			if v := l.importedValue(f, i); v.kind == isModule {
				if v = l.inModule(v.files, name); v.kind != isMissing {
					return v
				}
			}
		}
	}
	if e := f.vars[name]; e != nil {
		return l.eval(f, nil, e)
	}
	if languageGroup(f) == "c" {
		if v := l.cFind(f, name, false); v.kind == isDef {
			return v
		}
	}
	return value{kind: isExternal, name: name} // such as console or len
}

func (l *linker) inPackage(dir, name string, test bool) value {
	if d := l.packages[dir][name]; d != nil {
		return value{kind: isDef, def: d}
	}
	if test {
		if d := l.packages[dir+" test"][name]; d != nil {
			return value{kind: isDef, def: d}
		}
	}
	for _, f := range l.folders[dir] {
		if e := f.vars[name]; e != nil {
			return l.eval(f, nil, e)
		}
	}
	return value{kind: isMissing}
}

// member finds v.name.
func (l *linker) member(v value, name string) value {
	switch v.kind {
	case isExternal:
		return value{kind: isExternal, name: v.name + "." + name}
	case isModule:
		return l.inModule(v.files, name)
	case isDef, isInstance:
		if v.def.isType() {
			return l.inType(v.def, name)
		}
		return value{kind: isMissing}
	}
	return v
}

func (l *linker) inType(d *def, name string) value {
	if l.steps++; l.steps > maxSteps {
		return value{}
	}
	if m := d.file.byName[d.qualified+"."+name]; m != nil {
		return value{kind: isDef, def: m}
	}
	if d.file.Language == "go" { // methods can be in another file of the package
		if v := l.inPackage(path.Dir(d.file.Path), d.qualified+"."+name, true); v.kind == isDef {
			return v
		}
	}
	if languageGroup(d.file) == "c" { // a method defined outside its class, in another file
		if v := l.cFind(d.file, d.qualified+"."+name, false); v.kind == isDef {
			return v
		}
	}
	if e := d.fields[name]; e != nil {
		return l.eval(d.file, nil, e)
	}
	for _, b := range d.bases {
		switch base := l.eval(d.file, nil, b); base.kind {
		case isDef:
			if v := l.inType(base.def, name); v.kind != isMissing {
				return v
			}
		case isExternal:
			return value{kind: isExternal, name: base.name + "." + name}
		}
	}
	return value{kind: isMissing}
}

// inModule finds a name that files make available to others.
func (l *linker) inModule(files []*File, name string) value {
	if l.steps++; l.steps > maxSteps {
		return value{}
	}
	for _, f := range files {
		if f.Language == "go" {
			return l.inPackage(path.Dir(f.Path), name, false)
		}
		if local, ok := f.exports[name]; ok {
			return l.lookup(f, nil, local)
		}
		if d := f.byName[name]; d != nil {
			return value{kind: isDef, def: d}
		}
		if e := f.vars[name]; e != nil {
			return l.eval(f, nil, e)
		}
		for _, i := range f.imports {
			if i.alias == name && (i.export || f.Language == "python") {
				return l.importedValue(f, i)
			}
		}
		for _, i := range f.imports {
			if i.name == "*" {
				if v := l.importedValue(f, i); v.kind == isModule {
					if v = l.inModule(v.files, name); v.kind != isMissing {
						return v
					}
				}
			}
		}
		if f.Language == "python" && path.Base(f.Path) == "__init__.py" { // a module in the package
			if m := l.files[path.Join(path.Dir(f.Path), name+".py")]; m != nil {
				return value{kind: isModule, files: []*File{m}}
			}
			if m := l.files[path.Join(path.Dir(f.Path), name, "__init__.py")]; m != nil {
				return value{kind: isModule, files: []*File{m}}
			}
		}
		if name == "default" { // CommonJS modules have no default export
			return value{kind: isModule, files: files}
		}
	}
	return value{kind: isMissing}
}

func (l *linker) importedValue(f *File, i importing) value {
	files := l.resolve(f, i.module)
	if len(files) == 0 {
		// from package import module, for a package without __init__.py
		if i.name != "" && f.Language == "python" {
			if files := l.resolve(f, pythonJoin(i.module, i.name)); len(files) > 0 {
				return value{kind: isModule, files: files}
			}
		}
		name := i.module
		if i.name != "" && i.name != "*" && i.name != "default" {
			name += "." + i.name
		}
		return value{kind: isExternal, name: name}
	}
	if i.name == "" || i.name == "*" {
		return value{kind: isModule, files: files}
	}
	return l.inModule(files, i.name)
}

func pythonJoin(module, name string) string {
	if strings.HasSuffix(module, ".") {
		return module + name
	}
	return module + "." + name
}

// imported returns the files that an import loads.
func (l *linker) imported(f *File, i importing) []*File {
	files := l.resolve(f, i.module)
	if f.Language == "java" && i.name != "*" { // import a.b.C loads the file of C, not the whole package
		class, _, _ := strings.Cut(i.name, ".")
		for _, m := range files {
			if d := m.byName[class]; d != nil && d.owner == "" {
				return []*File{m}
			}
		}
		return nil
	}
	if f.Language == "python" && i.name != "" && i.name != "*" {
		files = append(slices.Clone(files), l.resolve(f, pythonJoin(i.module, i.name))...)
	}
	return files
}

// resolve returns the files of a module, or nothing for libraries.
func (l *linker) resolve(f *File, module string) []*File {
	switch languageGroup(f) {
	case "go":
		for _, m := range l.modules {
			if rest, ok := strings.CutPrefix(module, m.name); ok && (rest == "" || rest[0] == '/') {
				if files := l.folders[path.Join(m.dir, rest)]; len(files) > 0 {
					return files
				}
			}
		}
	case "python":
		return l.resolvePython(f, module)
	case "c":
		if found := l.resolveInclude(f, module); found != nil {
			return []*File{found}
		}
	case "java":
		return l.javaPkgs[module]
	case "javascript":
		dir := path.Dir(f.Path)
		if strings.HasPrefix(module, ".") {
			return l.javascriptFile(path.Join(dir, module))
		}
		// @/name and ~/name usually mean a folder above, or its src folder.
		if rest, ok := strings.CutPrefix(strings.TrimPrefix(module, "@"), "/"); ok || strings.HasPrefix(module, "~/") {
			rest = strings.TrimPrefix(rest, "~/")
			for ; ; dir = path.Dir(dir) {
				for _, base := range []string{path.Join(dir, "src"), dir} {
					if files := l.javascriptFile(path.Join(base, rest)); files != nil {
						return files
					}
				}
				if dir == "." {
					break
				}
			}
		}
	}
	return nil
}

func (l *linker) javascriptFile(name string) []*File {
	names := []string{name}
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".mjs", ".cjs"} {
		names = append(names, name+ext)
	}
	// TypeScript code imports name.js when the file is name.ts.
	if base, ok := strings.CutSuffix(name, path.Ext(name)); ok && strings.Contains(path.Ext(name), "js") {
		names = append(names, base+".ts", base+".tsx", base+".mts")
	}
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx"} {
		names = append(names, path.Join(name, "index"+ext))
	}
	for _, n := range names {
		if f := l.files[n]; f != nil && languageGroup(f) == "javascript" {
			return []*File{f}
		}
	}
	return nil
}

func (l *linker) resolvePython(f *File, module string) []*File {
	name := strings.TrimLeft(module, ".")
	levels := len(module) - len(name)
	name = strings.ReplaceAll(name, ".", "/")
	find := func(dir string) []*File {
		for _, n := range []string{path.Join(dir, name) + ".py", path.Join(dir, name, "__init__.py")} {
			if m := l.files[n]; m != nil && m != f {
				return []*File{m}
			}
		}
		return nil
	}
	dir := path.Dir(f.Path)
	if levels > 0 {
		for range levels - 1 {
			dir = path.Dir(dir)
		}
		return find(dir)
	}
	// Python looks in the folders that packages are installed from or run from.
	// Those have no __init__.py themselves.
	var roots []string
	for ; ; dir = path.Dir(dir) {
		if l.files[path.Join(dir, "__init__.py")] == nil {
			roots = append(roots, dir)
		}
		if dir == "." {
			break
		}
	}
	slices.Reverse(roots)
	for _, root := range append(roots, "src", "lib") {
		if files := find(root); files != nil {
			return files
		}
	}
	return nil
}

// resolveInclude finds the file that #include "name" or #include <name> loads.
// Build files say where to look, but kadi does not read them, so it looks next
// to the file, then in each folder above it and their include and src folders,
// and last for the only file anywhere that ends with name.
func (l *linker) resolveInclude(f *File, module string) *File {
	system := strings.HasPrefix(module, "<")
	name := strings.Trim(module, "<>")
	if name == "" {
		return nil
	}
	try := func(n string) *File {
		if m := l.files[n]; m != nil && m != f && languageGroup(m) == "c" {
			return m
		}
		return nil
	}
	dir := path.Dir(f.Path)
	if !system {
		if m := try(path.Join(dir, name)); m != nil {
			return m
		}
	}
	for ; ; dir = path.Dir(dir) {
		for _, n := range []string{path.Join(dir, name), path.Join(dir, "include", name), path.Join(dir, "src", name)} {
			if m := try(n); m != nil {
				return m
			}
		}
		if dir == "." {
			break
		}
	}
	if strings.Contains(name, "..") {
		return nil
	}
	var found *File
	for _, m := range l.cfiles[path.Base(name)] {
		if m != f && (m.Path == name || strings.HasSuffix(m.Path, "/"+name)) {
			if found != nil {
				return nil // more than one, so no way to tell
			}
			found = m
		}
	}
	return found
}

// included returns the files that f includes, and the files they include.
func (l *linker) included(f *File) []*File {
	if list, ok := l.includes[f]; ok {
		return list
	}
	l.includes[f] = nil // stops loops
	seen := map[*File]bool{f: true}
	var list []*File
	queue := []*File{f}
	for len(queue) > 0 && len(list) < 500 {
		next := queue[0]
		queue = queue[1:]
		for _, i := range next.imports {
			if m := l.resolveInclude(next, i.module); m != nil && !seen[m] {
				seen[m] = true
				list = append(list, m)
				queue = append(queue, m)
			}
		}
	}
	l.includes[f] = list
	return list
}

// cFind finds a C or C++ function or type by qualified name. It prefers f
// itself, then the files it includes, then the source file that goes with one
// of those headers (shape.cpp for shape.h), then the same folder. Failing
// that, the only one with this name anywhere is a guess.
func (l *linker) cFind(f *File, name string, typeOnly bool) value {
	var all []*def
	for _, d := range l.cdefs[name] {
		if !typeOnly || d.isType() {
			all = append(all, d)
		}
	}
	if len(all) == 0 {
		return value{kind: isMissing}
	}
	pick := func(ok func(*File) bool) *def {
		for _, d := range all {
			if ok(d.file) {
				return d
			}
		}
		return nil
	}
	if d := pick(func(m *File) bool { return m == f }); d != nil {
		return value{kind: isDef, def: d}
	}
	included := l.included(f)
	if d := pick(func(m *File) bool { return slices.Contains(included, m) }); d != nil {
		return value{kind: isDef, def: d}
	}
	// For a header, the source files that include it.
	if d := pick(func(m *File) bool { return slices.Contains(l.included(m), f) }); d != nil {
		return value{kind: isDef, def: d}
	}
	stem := func(name string) string { return strings.TrimSuffix(path.Base(name), path.Ext(name)) }
	pairs := map[string]bool{stem(f.Path): true}
	for _, m := range included {
		pairs[stem(m.Path)] = true
	}
	if d := pick(func(m *File) bool { return pairs[stem(m.Path)] }); d != nil {
		return value{kind: isDef, def: d}
	}
	// Failing that, a guess, if only one has the name in this folder or anywhere.
	var near []*def
	for _, d := range all {
		if path.Dir(d.file.Path) == path.Dir(f.Path) {
			near = append(near, d)
		}
	}
	if len(near) == 1 {
		return value{kind: isDef, def: near[0], guess: true}
	}
	if len(near) == 0 && len(all) == 1 {
		return value{kind: isDef, def: all[0], guess: true}
	}
	return value{kind: isMissing}
}

// cDocs gives a C or C++ function without a comment the comment on its
// declaration, which is usually in a header.
func (l *linker) cDocs() {
	for _, f := range l.files {
		for name, doc := range f.protos {
			for _, d := range l.cdefs[name] {
				if d.doc == "" && (d.file == f || slices.Contains(l.included(d.file), f) || slices.Contains(l.included(f), d.file)) {
					d.doc = doc
				}
			}
		}
	}
}
