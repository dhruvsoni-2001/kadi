package code

import (
	"maps"
	"path"
	"regexp"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// pythonRoute matches @app.get("/path") and similar.
var pythonRoute = regexp.MustCompile(`^@[\w.]+\.(?:route|get|post|put|patch|delete|websocket)\(`)

var pythonMain = regexp.MustCompile(`(?m)^if __name__ == ["']__main__["']`)

func (w *walker) visitPython(n *ts.Node, s scope) {
	switch n.Kind() {
	case "import_statement", "import_from_statement":
		w.pythonImport(n)
		return
	case "decorated_definition":
		route := false
		for _, c := range named(n) {
			if c.Kind() == "decorator" {
				w.visitAll(&c, s)
				route = route || pythonRoute.MatchString(w.text(&c))
			}
		}
		before := len(w.file.defs)
		w.visit(n.ChildByFieldName("definition"), s)
		if route && len(w.file.defs) > before {
			d := w.file.defs[before]
			d.entry = "route"
			for _, c := range named(n) {
				if c.Kind() != "decorator" {
					continue
				}
				text := w.short(&c, 3*maxCondition)
				m := pythonRouteCall.FindStringSubmatch(text)
				if m == nil || m[1] == "websocket" {
					continue
				}
				d.http, d.httpPath = strings.ToUpper(m[1]), m[2]
				if m[1] == "route" || m[1] == "api_route" {
					d.http = "GET"
					if m[1] == "api_route" {
						d.http = "ANY"
					}
					if methods := pythonMethods.FindStringSubmatch(text); methods != nil {
						d.http = strings.ToUpper(methods[1])
					}
				}
			}
		}
		return
	case "function_definition":
		w.pythonFunction(n, s)
		return
	case "class_definition":
		w.pythonClass(n, s)
		return
	case "type":
		return
	case "lambda":
		inner := s.closure(store.Callback)
		if p := n.ChildByFieldName("parameters"); p != nil {
			w.hide(p, inner)
		}
		w.visit(n.ChildByFieldName("body"), inner)
		return
	case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
		// In [f(x) for x in items], items comes first.
		inner := s
		inner.inLoop = true
		inner.vars = maps.Clone(s.vars)
		for _, c := range named(n) {
			if c.Kind() == "for_in_clause" {
				w.visit(c.ChildByFieldName("right"), s)
				w.hide(c.ChildByFieldName("left"), inner)
			}
		}
		for _, c := range named(n) {
			if c.Kind() != "for_in_clause" {
				w.visit(&c, inner)
			}
		}
		return
	case "call":
		fun := n.ChildByFieldName("function")
		w.visitAll(fun, s)
		w.arguments(n.ChildByFieldName("arguments"), s)
		if text := w.text(fun); text != "super" {
			w.addCall(n, w.expression(fun, s), text, s)
		}
		return
	case "assignment":
		w.pythonAssignment(n, s)
		return
	case "as_pattern": // with f() as x
		w.visitAll(n, s)
		if parts := named(n); len(parts) == 2 {
			s.vars[w.text(&parts[1])] = w.expression(&parts[0], s)
		}
		return
	}
	w.visitAll(n, s)
}

func (w *walker) pythonAssignment(n *ts.Node, s scope) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	w.visit(right, s)
	w.visit(left, s)
	if left == nil {
		return
	}
	value := w.expression(right, s)
	if t := n.ChildByFieldName("type"); t != nil {
		value = w.typed(t)
	}
	name := w.text(left)
	switch left.Kind() {
	case "identifier":
		s.vars[name] = value
		if s.class != nil {
			s.class.fields[name] = value
		}
	case "pattern_list", "tuple_pattern":
		w.hide(left, s)
	case "attribute":
		if field, ok := strings.CutPrefix(name, "self."); ok && s.def != nil {
			if class := w.file.byName[s.def.owner]; class != nil && (class.fields[field] == nil || class.fields[field].kind == exprUnknown) {
				class.fields[field] = value
			}
		}
	}
}

func (w *walker) pythonImport(n *ts.Node) {
	module := w.text(n.ChildByFieldName("module_name"))
	add := func(module, name, alias string) {
		w.file.imports = append(w.file.imports, importing{module: module, name: name, alias: alias, line: line(n)})
	}
	if module != "" {
		add(module, "", "")
		for _, c := range named(n) {
			if c.Kind() == "wildcard_import" {
				add(module, "*", "")
			}
		}
	}
	for _, c := range fields(n, "name") {
		name, alias := w.text(&c), w.text(&c)
		if c.Kind() == "aliased_import" {
			name, alias = w.text(c.ChildByFieldName("name")), w.text(c.ChildByFieldName("alias"))
		}
		if module == "" {
			add(name, "", alias) // "import a.b" gives the alias "a.b"
		} else {
			add(module, name, alias)
		}
	}
}

func (w *walker) pythonFunction(n *ts.Node, s scope) {
	name, body := w.text(n.ChildByFieldName("name")), n.ChildByFieldName("body")
	if name == "" {
		return
	}
	kind := "function"
	if s.class != nil {
		kind = "method"
	}
	d := w.addDef(n, body, s, name, kind)
	w.docstring(body, d)
	if base := path.Base(w.file.Path); strings.HasPrefix(name, "test") && (strings.HasPrefix(base, "test") || strings.HasSuffix(base, "_test.py")) {
		d.entry = "test"
	}
	if t := n.ChildByFieldName("return_type"); t != nil {
		d.returns = []*expr{w.typed(t)}
	}
	inner := s.inside(d)
	for i, p := range named(n.ChildByFieldName("parameters")) {
		if i == 0 && s.class != nil && p.Kind() == "identifier" { // self
			inner.vars[w.text(&p)] = wrap(exprValue, "", &expr{kind: exprName, name: s.class.qualified})
			inner.vars["super"] = &expr{kind: exprSuper, name: s.class.qualified}
			continue
		}
		name := &p
		switch p.Kind() {
		case "typed_parameter":
			name = p.NamedChild(0)
		case "default_parameter", "typed_default_parameter":
			name = p.ChildByFieldName("name")
			outside := s
			outside.class = nil
			w.visit(p.ChildByFieldName("value"), outside) // runs once, when the function is defined
		}
		if name != nil {
			w.hide(name, inner)
			if name.Kind() == "identifier" {
				inner.vars[w.text(name)] = w.typed(p.ChildByFieldName("type"))
			}
		}
	}
	w.visit(body, inner)
}

// docstring uses the string at the start of body as the description of d.
func (w *walker) docstring(body *ts.Node, d *def) {
	if body == nil || body.NamedChildCount() == 0 {
		return
	}
	first := body.NamedChild(0)
	if first.Kind() == "expression_statement" {
		first = first.NamedChild(0)
	}
	if first != nil && first.Kind() == "string" {
		d.doc = cleanDoc(strings.Trim(w.text(first), "rRuUbB\"'"), " \t\r")
	}
}

func (w *walker) pythonClass(n *ts.Node, s scope) {
	name, body := w.text(n.ChildByFieldName("name")), n.ChildByFieldName("body")
	if name == "" {
		return
	}
	d := w.addDef(n, body, s, name, "class")
	w.docstring(body, d)
	for _, b := range named(n.ChildByFieldName("superclasses")) {
		if b.Kind() != "keyword_argument" {
			d.bases = append(d.bases, w.expression(&b, s))
		}
	}
	// The class body runs when the class is defined.
	members := s
	members.class = d
	members.vars = maps.Clone(s.vars)
	w.visit(body, members)
}
