package code

import (
	"maps"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Spring's annotations for web routes, with the method each one stands for.
var springRoute = map[string]string{"GetMapping": "GET", "PostMapping": "POST", "PutMapping": "PUT",
	"DeleteMapping": "DELETE", "PatchMapping": "PATCH", "RequestMapping": "ANY"}

// JAX-RS marks the method with an annotation of its own.
var jaxMethods = map[string]string{"GET": "GET", "POST": "POST", "PUT": "PUT", "DELETE": "DELETE", "PATCH": "PATCH", "HEAD": "HEAD", "OPTIONS": "OPTIONS"}

func (w *walker) visitJava(n *ts.Node, s scope) {
	switch n.Kind() {
	case "line_comment", "block_comment":
		return
	case "package_declaration":
		if p := n.NamedChild(0); p != nil {
			w.file.pkg = w.text(p)
		}
		return
	case "import_declaration":
		w.javaImport(n)
		return
	case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
		w.javaType(n, s)
		return
	case "method_declaration", "constructor_declaration", "compact_constructor_declaration":
		w.javaMethod(n, s)
		return
	case "field_declaration":
		for _, d := range fields(n, "declarator") {
			w.visit(d.ChildByFieldName("value"), s)
		}
		if s.class != nil {
			for _, d := range fields(n, "declarator") {
				s.class.fields[w.text(d.ChildByFieldName("name"))] = w.typed(n.ChildByFieldName("type"))
			}
		}
		return
	case "local_variable_declaration":
		t := n.ChildByFieldName("type")
		for _, d := range fields(n, "declarator") {
			value := d.ChildByFieldName("value")
			w.visit(value, s)
			held := w.typed(t)
			if w.text(t) == "var" {
				held = w.expression(value, s)
			}
			s.vars[w.text(d.ChildByFieldName("name"))] = held
		}
		return
	case "enhanced_for_statement": // for (Item i : items)
		w.visit(n.ChildByFieldName("value"), s)
		loop := s
		loop.inLoop = true
		loop.vars = maps.Clone(s.vars)
		loop.vars[w.text(n.ChildByFieldName("name"))] = w.typed(n.ChildByFieldName("type"))
		w.visit(n.ChildByFieldName("body"), loop)
		return
	case "method_invocation":
		object, name := n.ChildByFieldName("object"), n.ChildByFieldName("name")
		w.visit(object, s)
		w.arguments(n.ChildByFieldName("arguments"), s)
		fun := &expr{kind: exprName, name: w.text(name)}
		text := w.text(name)
		if object != nil {
			fun = wrap(exprField, w.text(name), w.expression(object, s))
			text = w.short(object, maxCondition) + "." + text
		}
		w.addCall(n, fun, text, s)
		return
	case "object_creation_expression":
		w.visit(n.ChildByFieldName("object"), s)
		w.arguments(n.ChildByFieldName("arguments"), s)
		t := n.ChildByFieldName("type")
		if e := w.javaTypeName(t); e.kind != exprUnknown {
			w.addCall(n, e, "new "+w.text(t), s)
		}
		if body := lastNamed(n); body != nil && body.Kind() == "class_body" { // an anonymous class
			w.visit(body, s.closure(store.Callback))
		}
		return
	case "method_reference": // Order::total, passed on to be called later
		if parts := named(n); len(parts) == 2 {
			inner := s
			inner.timing = store.Callback
			fun := wrap(exprField, w.text(&parts[1]), w.expression(&parts[0], s))
			if w.text(&parts[1]) == "new" {
				fun = w.javaTypeName(&parts[0])
			}
			w.addCall(n, fun, w.text(n), inner).reference = true
		}
		return
	case "lambda_expression":
		inner := s.closure(store.Callback)
		if p := n.ChildByFieldName("parameters"); p != nil {
			w.hide(p, inner)
		}
		w.visit(n.ChildByFieldName("body"), inner)
		return
	case "switch_expression", "switch_statement":
		w.visit(n.ChildByFieldName("condition"), s)
		for _, c := range named(n.ChildByFieldName("body")) {
			label := c.NamedChild(0)
			when := s.when("no other case matches")
			if label != nil && label.Kind() == "switch_label" && label.NamedChildCount() > 0 {
				when = s.when("case " + w.short(label.NamedChild(0), maxCondition))
			}
			for _, part := range named(&c) {
				if part.Kind() != "switch_label" {
					w.visit(&part, when)
				}
			}
		}
		return
	case "block", "constructor_body":
		s.vars = maps.Clone(s.vars)
	}
	w.visitAll(n, s)
}

func lastNamed(n *ts.Node) *ts.Node {
	if c := n.NamedChildCount(); c > 0 {
		return n.NamedChild(c - 1)
	}
	return nil
}

func (w *walker) javaImport(n *ts.Node) {
	target := n.NamedChild(0)
	if target == nil {
		return
	}
	full := w.text(target)
	static, all := false, false
	for _, c := range children(n) {
		switch c.Kind() {
		case "static":
			static = true
		case "asterisk":
			all = true
		}
	}
	i := importing{line: line(n)}
	switch {
	case all && static: // import static a.b.C.*: rarely worth following
		return
	case all: // import a.b.*
		i.module, i.name = full, "*"
	case static: // import static a.b.C.m
		module, method, _ := cutLast(full, ".")
		pkg, class, _ := cutLast(module, ".")
		i.module, i.name, i.alias = pkg, class+"."+method, method
	default: // import a.b.C
		i.module, i.name, _ = cutLast(full, ".")
		i.alias = i.name
	}
	w.file.imports = append(w.file.imports, i)
}

// javaAnnotations returns the annotations in the modifiers of n, by name, with
// the address or path they give, if any.
func (w *walker) javaAnnotations(n *ts.Node) map[string]string {
	found := map[string]string{}
	for _, c := range children(n) {
		if c.Kind() != "modifiers" {
			continue
		}
		for _, a := range named(&c) {
			if a.Kind() != "annotation" && a.Kind() != "marker_annotation" {
				continue
			}
			name := w.text(a.ChildByFieldName("name"))
			if i := strings.LastIndex(name, "."); i >= 0 {
				name = name[i+1:]
			}
			value := ""
			for _, arg := range named(a.ChildByFieldName("arguments")) {
				switch {
				case arg.Kind() == "string_literal" && value == "":
					value = strings.Trim(w.text(&arg), `"`)
				case arg.Kind() == "element_value_pair":
					key, v := w.text(arg.ChildByFieldName("key")), arg.ChildByFieldName("value")
					switch {
					case (key == "value" || key == "path") && v != nil:
						if v.Kind() == "element_value_array_initializer" { // {"/a", "/b"}: the first
							v = v.NamedChild(0)
						}
						if v != nil && v.Kind() == "string_literal" {
							value = strings.Trim(w.text(v), `"`)
						}
					case key == "method" && v != nil: // method = RequestMethod.POST
						text := w.text(v)
						found["method"] = strings.ToUpper(text[strings.LastIndex(text, ".")+1:])
					}
				case arg.Kind() == "element_value_array_initializer" && value == "":
					if first := arg.NamedChild(0); first != nil && first.Kind() == "string_literal" {
						value = strings.Trim(w.text(first), `"`)
					}
				}
			}
			found[name] = value
		}
	}
	return found
}

func (w *walker) javaType(n *ts.Node, s scope) {
	name, body := w.text(n.ChildByFieldName("name")), n.ChildByFieldName("body")
	if name == "" {
		return
	}
	kind := strings.TrimSuffix(n.Kind(), "_declaration")
	if kind == "annotation_type" {
		kind = "annotation"
	}
	d := w.addDef(n, body, s, name, kind)
	annotations := w.javaAnnotations(n)
	if path, ok := annotations["RequestMapping"]; ok {
		d.httpPath = path
	} else if path, ok := annotations["Path"]; ok { // JAX-RS
		d.httpPath = path
	}
	for _, field := range []string{"superclass", "interfaces"} {
		for _, t := range typeNames(n.ChildByFieldName(field)) {
			d.bases = append(d.bases, w.javaTypeName(&t))
		}
	}
	for _, c := range named(n) {
		if c.Kind() == "extends_interfaces" {
			for _, t := range typeNames(&c) {
				d.bases = append(d.bases, w.javaTypeName(&t))
			}
		}
	}
	if p := n.ChildByFieldName("parameters"); p != nil && kind == "record" { // record Point(int x, int y)
		for _, c := range named(p) {
			d.fields[w.text(c.ChildByFieldName("name"))] = w.typed(c.ChildByFieldName("type"))
		}
	}
	// Fields first, because a method may come before the field it uses.
	members := s
	members.class = d
	members.def = nil
	members.vars = maps.Clone(s.vars)
	for _, m := range named(body) {
		if m.Kind() == "field_declaration" {
			for _, v := range fields(&m, "declarator") {
				d.fields[w.text(v.ChildByFieldName("name"))] = w.typed(m.ChildByFieldName("type"))
			}
		}
	}
	w.visit(body, members)
}

// typeNames returns the types listed under n, as in extends A implements B, C.
func typeNames(n *ts.Node) []ts.Node {
	var list []ts.Node
	for _, c := range named(n) {
		switch c.Kind() {
		case "type_list":
			list = append(list, typeNames(&c)...)
		case "type_identifier", "scoped_type_identifier", "generic_type":
			list = append(list, c)
		}
	}
	return list
}

func (w *walker) javaMethod(n *ts.Node, s scope) {
	body := n.ChildByFieldName("body")
	name := w.text(n.ChildByFieldName("name"))
	if name == "" {
		return
	}
	d := w.addDef(n, body, s, name, "method")
	if s.class == nil {
		d.kind = "function"
	}
	if t := n.ChildByFieldName("type"); t != nil {
		d.returns = []*expr{w.typed(t)}
	}
	annotations := w.javaAnnotations(n)
	for a, method := range springRoute {
		if path, ok := annotations[a]; ok {
			d.http, d.httpPath = method, path
			if m := annotations["method"]; a == "RequestMapping" && jaxMethods[m] != "" {
				d.http = m
			}
		}
	}
	for a, method := range jaxMethods {
		if _, ok := annotations[a]; ok {
			d.http, d.httpPath = method, annotations["Path"]
		}
	}
	switch {
	case hasKey(annotations, "Test") || hasKey(annotations, "ParameterizedTest"):
		d.entry = "test"
	case name == "main" && strings.Contains(w.short(n, maxSignature), "static"):
		d.entry = "main"
		w.file.entry = "main"
	}
	inner := s.inside(d)
	if s.class != nil {
		inner.vars["this"] = wrap(exprValue, "", &expr{kind: exprName, name: s.class.qualified})
		inner.vars["super"] = &expr{kind: exprSuper, name: s.class.qualified}
	}
	for _, p := range named(n.ChildByFieldName("parameters")) {
		if p.Kind() == "formal_parameter" || p.Kind() == "spread_parameter" {
			if name := p.ChildByFieldName("name"); name != nil {
				inner.vars[w.text(name)] = w.typed(p.ChildByFieldName("type"))
			} else if last := lastNamed(&p); last != nil { // spread_parameter: Type... name
				inner.vars[w.text(last.ChildByFieldName("name"))] = unknown
			}
		}
	}
	w.visit(body, inner)
}

func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// javaTypeName returns the type written at n itself, not a value of it.
func (w *walker) javaTypeName(n *ts.Node) *expr {
	if n == nil {
		return unknown
	}
	switch n.Kind() {
	case "type_identifier", "identifier":
		return &expr{kind: exprName, name: w.text(n)}
	case "scoped_type_identifier", "scoped_identifier": // a.b.C or Outer.Inner
		parts := named(n)
		if len(parts) == 2 {
			return wrap(exprField, w.text(&parts[1]), w.javaTypeName(&parts[0]))
		}
	case "generic_type":
		return w.javaTypeName(n.NamedChild(0))
	}
	return unknown
}
