package code

import (
	"maps"
	"regexp"
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// cppHeader finds C++ in a .h file, which may hold C or C++.
var cppHeader = regexp.MustCompile(`(?m)^\s*(?:class|namespace|template)\b|^\s*(?:public|private|protected):|\busing\s+namespace\b|::`)

// visitC reads C and C++. One walk serves both, as C++ grew out of C.
func (w *walker) visitC(n *ts.Node, s scope) {
	switch n.Kind() {
	case "preproc_include":
		p := n.ChildByFieldName("path")
		module := w.text(p)
		if p != nil && p.Kind() == "string_literal" {
			module = strings.Trim(module, `"`)
		}
		if module != "" {
			w.file.imports = append(w.file.imports, importing{module: module, line: line(n)})
		}
		return
	case "preproc_function_def": // #define name(x) ..., which code calls like a function
		if name := w.text(n.ChildByFieldName("name")); name != "" {
			inner := s
			inner.def, inner.class = nil, nil
			w.addDef(n, n.ChildByFieldName("value"), inner, name, "macro")
		}
		return
	case "preproc_def", "preproc_call":
		return
	case "preproc_if", "preproc_elif": // #if defined(X) is not a call
		condition := n.ChildByFieldName("condition")
		for _, c := range children(n) {
			if !same(&c, condition) {
				w.visit(&c, s)
			}
		}
		return
	case "function_definition":
		w.cFunction(n, s)
		return
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		w.cType(n, n.ChildByFieldName("name"), s)
		return
	case "type_definition": // typedef struct { ... } name;
		if t := n.ChildByFieldName("type"); t != nil && t.ChildByFieldName("body") != nil && t.ChildByFieldName("name") == nil {
			if names := fields(n, "declarator"); len(names) > 0 {
				w.cType(t, &names[0], s)
				return
			}
		}
	case "field_declaration":
		w.visit(n.ChildByFieldName("default_value"), s)
		if s.class != nil {
			for _, d := range fields(n, "declarator") {
				if f := cFunctionDeclarator(&d); f != nil {
					w.proto(n, f, s)
				} else if name := cName(&d); name != nil {
					s.class.fields[w.text(name)] = w.typed(n.ChildByFieldName("type"))
				}
			}
		}
		if t := n.ChildByFieldName("type"); t != nil && t.ChildByFieldName("body") != nil {
			w.visit(t, s) // a type declared inside another
		}
		return
	case "declaration":
		w.cDeclaration(n, s)
		return
	case "call_expression":
		fun := n.ChildByFieldName("function")
		w.visitAll(fun, s)
		w.arguments(n.ChildByFieldName("arguments"), s)
		if fun != nil && fun.Kind() != "primitive_type" {
			w.addCall(n, w.expression(fun, s), w.text(fun), s)
		}
		return
	case "new_expression":
		w.visitAll(n.ChildByFieldName("arguments"), s)
		w.visit(n.ChildByFieldName("placement"), s)
		if t := w.cTypeName(n.ChildByFieldName("type")); t.kind != exprUnknown {
			w.addCall(n, t, "new "+w.text(n.ChildByFieldName("type")), s)
		}
		return
	case "lambda_expression":
		inner := s.closure(store.Callback)
		if d := n.ChildByFieldName("declarator"); d != nil {
			w.cParameters(d.ChildByFieldName("parameters"), inner)
		}
		w.visit(n.ChildByFieldName("body"), inner)
		return
	case "for_range_loop": // for (auto x : items)
		w.visit(n.ChildByFieldName("right"), s)
		loop := s
		loop.inLoop = true
		loop.vars = maps.Clone(s.vars)
		if name := cName(n.ChildByFieldName("declarator")); name != nil {
			loop.vars[w.text(name)] = unknown
		}
		w.visit(n.ChildByFieldName("body"), loop)
		return
	case "case_statement":
		if v := n.ChildByFieldName("value"); v != nil {
			w.visitAll(n, s.when("case "+w.short(v, maxCondition)))
		} else {
			w.visitAll(n, s.when("no other case matches"))
		}
		return
	case "compound_statement":
		s.vars = maps.Clone(s.vars)
	case "template_argument_list", "type_descriptor", "primitive_type", "sized_type_specifier":
		return
	}
	w.visitAll(n, s)
}

// cName returns the name inside a declarator such as *name, &name or name(int).
func cName(n *ts.Node) *ts.Node {
	for n != nil {
		switch n.Kind() {
		case "identifier", "field_identifier", "type_identifier", "qualified_identifier",
			"destructor_name", "operator_name", "template_function", "namespace_identifier":
			return n
		case "reference_declarator", "parenthesized_declarator":
			n = n.NamedChild(n.NamedChildCount() - 1)
		default:
			n = n.ChildByFieldName("declarator")
		}
	}
	return nil
}

// cFunctionDeclarator returns the part of a declarator that has the parameters.
func cFunctionDeclarator(n *ts.Node) *ts.Node {
	for n != nil && n.Kind() != "function_declarator" {
		if n.Kind() == "reference_declarator" {
			n = n.NamedChild(n.NamedChildCount() - 1)
			continue
		}
		n = n.ChildByFieldName("declarator")
	}
	return n
}

func (w *walker) cFunction(n *ts.Node, s scope) {
	declarator := cFunctionDeclarator(n.ChildByFieldName("declarator"))
	nameNode := cName(declarator)
	body := n.ChildByFieldName("body")
	if nameNode == nil || body == nil {
		w.visitAll(n, s)
		return
	}
	name, owner := w.text(nameNode), ""
	if nameNode.Kind() == "qualified_identifier" { // Circle::area, defined outside its class
		owner, name = cScopes(name)
		if i := strings.LastIndex(owner, "::"); i >= 0 {
			owner = owner[i+2:] // the class, without its namespace
		}
	}
	if nameNode.Kind() == "template_function" {
		name = w.text(nameNode.ChildByFieldName("name"))
	}
	kind := "function"
	if s.class != nil || owner != "" {
		kind = "method"
	}
	inner := s
	inner.def = nil
	d := w.addDef(n, body, inner, name, kind)
	if owner != "" && s.class == nil {
		d.owner = owner
		delete(w.file.byName, d.qualified)
		d.qualified = owner + "." + name
		for base, i := d.qualified, 2; w.file.byName[d.qualified] != nil; i++ {
			d.qualified = base + "~" + strconv.Itoa(i)
		}
		w.file.byName[d.qualified] = d
	}
	if name == "main" && kind == "function" {
		d.entry = "main"
		w.file.entry = "main"
	}
	if t := n.ChildByFieldName("type"); t != nil {
		d.returns = []*expr{w.typed(t)}
	}
	scope := s.inside(d)
	if d.owner != "" {
		scope.vars["this"] = wrap(exprValue, "", &expr{kind: exprName, name: d.owner})
	}
	w.cParameters(declarator.ChildByFieldName("parameters"), scope)
	for _, c := range named(n) { // constructor initialisers run before the body
		if c.Kind() == "field_initializer_list" {
			w.visit(&c, scope)
		}
	}
	w.visit(body, scope)
}

// cScopes splits a::b::c into a::b and c.
func cScopes(name string) (string, string) {
	if i := strings.LastIndex(name, "::"); i >= 0 {
		return name[:i], name[i+2:]
	}
	return "", name
}

func (w *walker) cParameters(list *ts.Node, s scope) {
	for _, p := range named(list) {
		if name := cName(p.ChildByFieldName("declarator")); name != nil {
			s.vars[w.text(name)] = w.typed(p.ChildByFieldName("type"))
		}
	}
}

func (w *walker) cType(n, nameNode *ts.Node, s scope) {
	body := n.ChildByFieldName("body")
	if body == nil || nameNode == nil {
		w.visitAll(n, s)
		return
	}
	kind := strings.TrimSuffix(n.Kind(), "_specifier")
	inner := s
	inner.def = nil
	_, name := cScopes(w.text(nameNode))
	d := w.addDef(n, body, inner, name, kind)
	for _, c := range named(n) {
		if c.Kind() == "base_class_clause" {
			for _, b := range named(&c) {
				if b.Kind() != "access_specifier" {
					d.bases = append(d.bases, w.cTypeName(&b))
				}
			}
		}
	}
	members := s
	members.class = d
	members.def = nil
	members.vars = maps.Clone(s.vars)
	w.visit(body, members)
}

func (w *walker) cDeclaration(n *ts.Node, s scope) {
	t := n.ChildByFieldName("type")
	if t != nil && t.ChildByFieldName("body") != nil {
		w.visit(t, s)
	}
	auto := t != nil && t.Kind() == "placeholder_type_specifier"
	for _, d := range fields(n, "declarator") {
		if f := cFunctionDeclarator(&d); f != nil && cName(&d) != nil && d.ChildByFieldName("value") == nil {
			w.proto(n, f, s) // a function declared here and defined elsewhere
			continue
		}
		value := d.ChildByFieldName("value")
		w.visit(value, s)
		name := cName(&d)
		if name == nil {
			continue
		}
		held := w.typed(t)
		if auto {
			held = w.expression(value, s)
		}
		if value != nil && (value.Kind() == "argument_list" || value.Kind() == "initializer_list") && !auto {
			// Circle c(2); runs the constructor.
			if c := w.cTypeName(t); c.kind != exprUnknown && t.Kind() != "primitive_type" {
				w.addCall(&d, c, w.text(t), s).implicit = true
			}
		}
		s.vars[w.text(name)] = held
	}
}

// cScoped returns the expression for a qualified name, given what its first
// scope refers to.
func (w *walker) cScoped(n *ts.Node, scope *expr) *expr {
	name := n.ChildByFieldName("name")
	for name != nil && name.Kind() == "qualified_identifier" {
		scope = wrap(exprField, w.text(name.ChildByFieldName("scope")), scope)
		name = name.ChildByFieldName("name")
	}
	if name != nil && (name.Kind() == "template_function" || name.Kind() == "template_type") {
		name = name.ChildByFieldName("name")
	}
	if scope.kind == exprUnknown { // ::name, from the top
		return &expr{kind: exprName, name: w.text(name)}
	}
	return wrap(exprField, w.text(name), scope)
}

// proto keeps the comment on a function that is declared but defined
// elsewhere, as C and C++ headers hold most of the descriptions.
func (w *walker) proto(n, declarator *ts.Node, s scope) {
	name := cName(declarator)
	if name == nil {
		return
	}
	doc := w.comment(n)
	if doc == "" {
		return
	}
	qualified := w.text(name)
	if name.Kind() == "qualified_identifier" {
		qualified = strings.ReplaceAll(qualified, "::", ".")
	}
	if s.class != nil {
		qualified = s.class.qualified + "." + qualified
	}
	if w.file.protos == nil {
		w.file.protos = map[string]string{}
	}
	w.file.protos[qualified] = doc
}

// cTypeName returns the type written at n itself, not a value of it.
func (w *walker) cTypeName(n *ts.Node) *expr {
	if n == nil {
		return unknown
	}
	switch n.Kind() {
	case "type_identifier", "identifier", "namespace_identifier":
		return &expr{kind: exprName, name: w.text(n)}
	case "qualified_identifier":
		return w.cScoped(n, w.cTypeName(n.ChildByFieldName("scope")))
	case "template_type":
		return w.cTypeName(n.ChildByFieldName("name"))
	case "struct_specifier", "class_specifier", "union_specifier", "enum_specifier":
		return w.cTypeName(n.ChildByFieldName("name"))
	}
	return unknown
}
