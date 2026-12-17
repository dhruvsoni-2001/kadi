package code

import (
	"maps"
	"path"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

var goBuiltins = map[string]bool{"append": true, "cap": true, "clear": true, "close": true, "complex": true, "copy": true,
	"delete": true, "imag": true, "len": true, "make": true, "max": true, "min": true, "new": true, "panic": true, "print": true,
	"println": true, "real": true, "recover": true, "bool": true, "byte": true, "error": true, "float32": true, "float64": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true, "rune": true, "string": true, "uint": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true, "any": true}

func (w *walker) visitGo(n *ts.Node, s scope) {
	switch n.Kind() {
	case "import_spec":
		i := importing{module: strings.Trim(w.text(n.ChildByFieldName("path")), "\"`"), line: line(n)}
		switch alias := w.text(n.ChildByFieldName("name")); alias {
		case "":
			i.alias = goPackageName(i.module)
		case ".":
			i.name = "*"
		case "_":
		default:
			i.alias = alias
		}
		w.file.imports = append(w.file.imports, i)
		return
	case "function_declaration", "method_declaration":
		w.goFunction(n, s)
		return
	case "type_spec", "type_alias":
		w.goType(n, s)
		return
	case "func_literal": // runs later, if something calls it
		inner := s.closure(store.Callback)
		w.goParameters(n.ChildByFieldName("parameters"), inner)
		w.visit(n.ChildByFieldName("body"), inner)
		return
	case "defer_statement":
		w.goCall(n.NamedChild(0), s, store.Deferred)
		return
	case "go_statement":
		w.goCall(n.NamedChild(0), s, store.Concurrent)
		return
	case "call_expression":
		w.goCall(n, s, s.timing)
		return
	case "short_var_declaration":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		w.visit(right, s)
		w.assign(named(left), named(right), s)
		return
	case "assignment_statement":
		w.visit(n.ChildByFieldName("right"), s)
		w.visit(n.ChildByFieldName("left"), s)
		return
	case "var_spec", "const_spec":
		value := n.ChildByFieldName("value")
		w.visit(value, s)
		names := fields(n, "name")
		if t := n.ChildByFieldName("type"); t != nil {
			for _, name := range names {
				s.vars[w.text(&name)] = w.typed(t)
			}
		} else {
			w.assign(names, named(value), s)
		}
		return
	case "block":
		s.vars = maps.Clone(s.vars) // names declared in a block end with it
	}
	w.visitAll(n, s)
}

// goPackageName guesses a package's name from its import path.
func goPackageName(module string) string {
	base := path.Base(module)
	if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" {
		base = path.Base(path.Dir(module)) // example.com/name/v2
	}
	if i := strings.Index(base, ".v"); i > 0 {
		base = base[:i] // gopkg.in/yaml.v3
	}
	return strings.TrimPrefix(base, "go-")
}

func (w *walker) goCall(n *ts.Node, s scope, timing store.Timing) {
	if n == nil || n.Kind() != "call_expression" {
		w.visit(n, s)
		return
	}
	// The arguments of a deferred call are worked out right away.
	fun, arguments := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fun.Kind() == "func_literal" { // func() { ... }()
		w.arguments(arguments, s)
		inner := s.closure(timing)
		w.goParameters(fun.ChildByFieldName("parameters"), inner)
		w.visit(fun.ChildByFieldName("body"), inner)
		return
	}
	w.visitAll(fun, s)
	w.arguments(arguments, s)
	e := w.expression(fun, s)
	if e.kind == exprName && goBuiltins[e.name] {
		return
	}
	s.timing = timing
	w.addCall(n, e, w.text(fun), s)
}

func (w *walker) goParameters(list *ts.Node, s scope) {
	for _, p := range named(list) {
		t := w.typed(p.ChildByFieldName("type"))
		if p.Kind() == "variadic_parameter_declaration" {
			t = unknown
		}
		for _, name := range fields(&p, "name") {
			s.vars[w.text(&name)] = t
		}
	}
}

func (w *walker) goFunction(n *ts.Node, s scope) {
	body, name := n.ChildByFieldName("body"), w.text(n.ChildByFieldName("name"))
	if name == "" {
		return
	}
	receiver, result := n.ChildByFieldName("receiver"), n.ChildByFieldName("result")
	var d *def
	if receiver != nil {
		owner := ""
		if parts := named(receiver); len(parts) > 0 {
			if t := w.typed(parts[0].ChildByFieldName("type")); t.x != nil {
				owner = t.x.name
			}
		}
		d = w.addDef(n, body, scope{class: &def{qualified: owner}}, name, "method")
	} else {
		d = w.addDef(n, body, scope{}, name, "function")
		d.entry = w.goEntry(n, name)
	}
	d.returns = w.goResults(result)
	inner := s.inside(d)
	w.goParameters(receiver, inner)
	w.goParameters(n.ChildByFieldName("parameters"), inner)
	if result != nil && result.Kind() == "parameter_list" {
		w.goParameters(result, inner)
	}
	w.visit(body, inner)
}

func (w *walker) goEntry(n *ts.Node, name string) string {
	if name == "init" {
		return "init"
	}
	if strings.HasSuffix(w.file.Path, "_test.go") {
		for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
			if strings.HasPrefix(name, prefix) {
				return "test"
			}
		}
	}
	if name == "main" {
		for _, c := range named(n.Parent()) {
			if c.Kind() == "package_clause" && w.text(c.NamedChild(0)) == "main" {
				return "main"
			}
		}
	}
	return ""
}

func (w *walker) goResults(n *ts.Node) []*expr {
	if n == nil {
		return nil
	}
	if n.Kind() != "parameter_list" {
		return []*expr{w.typed(n)}
	}
	var results []*expr
	for _, p := range named(n) {
		for range max(1, len(fields(&p, "name"))) {
			results = append(results, w.typed(p.ChildByFieldName("type")))
		}
	}
	return results
}

func (w *walker) goType(n *ts.Node, s scope) {
	t, name := n.ChildByFieldName("type"), w.text(n.ChildByFieldName("name"))
	if t == nil || name == "" {
		return
	}
	var d *def
	switch t.Kind() {
	case "struct_type":
		d = w.addDef(n, t, scope{def: s.def}, name, "struct")
		for _, f := range named(t.NamedChild(0)) {
			value := w.typed(f.ChildByFieldName("type"))
			names := fields(&f, "name")
			for _, name := range names {
				d.fields[w.text(&name)] = value
			}
			if len(names) == 0 && value.x != nil { // embedded
				d.bases = append(d.bases, value.x)
				d.fields[value.x.name] = value
			}
		}
	case "interface_type":
		d = w.addDef(n, t, scope{def: s.def}, name, "interface")
		for _, m := range named(t) {
			switch m.Kind() {
			case "method_elem":
				method := w.addDef(&m, nil, scope{class: d}, w.text(m.ChildByFieldName("name")), "method")
				method.returns = w.goResults(m.ChildByFieldName("result"))
			case "type_elem":
				if base := w.typed(&m); m.NamedChildCount() == 1 && base.x != nil {
					d.bases = append(d.bases, base.x)
				}
			}
		}
	default:
		d = w.addDef(n, nil, scope{def: s.def}, name, "type")
	}
	d.signature = "type " + d.signature
	if d.kind != "type" {
		d.signature += " " + d.kind
	}
}
