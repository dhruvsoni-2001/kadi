package code

import (
	"maps"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

var (
	// jsRoute matches app.get("/path", ...) and similar.
	jsRoute = regexp.MustCompile("(?i)^(?:\\w*app|\\w*router|server|fastify)\\.(?:get|post|put|patch|delete|all|use)\\s*\\(\\s*[\"'`]/")
	jsTest  = regexp.MustCompile(`^(?:describe|it|test)(?:\.\w+)?$`)
)

func isJSFunction(n *ts.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "arrow_function", "function_expression", "generator_function":
		return true
	}
	return false
}

func (w *walker) visitJS(n *ts.Node, s scope) {
	switch n.Kind() {
	case "import_statement":
		w.jsImport(n)
		return
	case "export_statement":
		w.jsExport(n, s)
		return
	case "function_declaration", "generator_function_declaration", "method_definition": // the last in {name() {}}
		w.jsFunction(n, n, s, w.text(n.ChildByFieldName("name")), "function")
		return
	case "class_declaration", "abstract_class_declaration", "class":
		w.jsClass(n, s)
		return
	case "interface_declaration":
		w.jsInterface(n, s)
		return
	case "type_alias_declaration":
		w.addDef(n, nil, s, w.text(n.ChildByFieldName("name")), "type")
		return
	case "enum_declaration":
		w.addDef(n, n.ChildByFieldName("body"), s, w.text(n.ChildByFieldName("name")), "enum")
		return
	case "type_annotation", "type_arguments", "type_parameters":
		return
	case "variable_declarator":
		w.jsVariable(n, s)
		return
	case "assignment_expression":
		w.jsAssignment(n, s)
		return
	case "pair": // {name: () => {}}
		key, value := w.text(n.ChildByFieldName("key")), n.ChildByFieldName("value")
		if isJSFunction(value) && isIdentifier(key) {
			w.jsFunction(n, value, s, key, "function")
			return
		}
	case "arrow_function", "function_expression", "generator_function":
		w.jsClosure(n, s, store.Callback)
		return
	case "call_expression":
		w.jsCall(n, s)
		return
	case "new_expression":
		constructor := n.ChildByFieldName("constructor")
		w.arguments(n.ChildByFieldName("arguments"), s)
		w.addCall(n, w.expression(constructor, s), "new "+w.text(constructor), s)
		return
	case "jsx_opening_element", "jsx_self_closing_element":
		// <Name/> runs a component; <div/> does not.
		w.visitAll(n, s)
		name := n.ChildByFieldName("name")
		if first, _ := utf8.DecodeRuneInString(w.text(name)); unicode.IsUpper(first) {
			w.addCall(n, w.expression(name, s), "<"+w.text(name)+">", s)
		}
		return
	case "statement_block":
		s.vars = maps.Clone(s.vars)
	}
	w.visitAll(n, s)
}

func (w *walker) jsClosure(n *ts.Node, s scope, timing store.Timing) {
	inner := s.closure(timing)
	w.jsParameters(n, inner)
	w.visit(n.ChildByFieldName("body"), inner)
}

func (w *walker) jsCall(n *ts.Node, s scope) {
	fun, arguments := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fun == nil {
		return
	}
	inner := fun
	for inner.Kind() == "parenthesized_expression" && inner.NamedChildCount() > 0 {
		inner = inner.NamedChild(0)
	}
	if isJSFunction(inner) { // (() => { ... })()
		w.arguments(arguments, s)
		w.jsClosure(inner, s, s.timing)
		return
	}
	text := w.text(fun)
	if text == "require" || text == "import" {
		if module := jsString(strings.Trim(w.text(arguments), "()")); module != "" {
			w.file.imports = append(w.file.imports, importing{module: module, line: line(n)})
			return
		}
	}
	w.visitAll(fun, s)
	before := len(w.file.calls)
	w.arguments(arguments, s)
	var routeMethod, routePath string
	if short := w.short(n, maxCondition); jsRoute.MatchString(short) {
		if m := jsRouteCall.FindStringSubmatch(short); m != nil {
			routeMethod, routePath = strings.ToUpper(m[1]), m[2]
			if routeMethod == "ALL" {
				routeMethod = "ANY"
			}
		}
		var handler *call // the last function passed; those before are middleware
		for _, c := range w.file.calls[before:] {
			c.route = c.reference
			if c.reference {
				handler = c
			}
		}
		if handler != nil {
			handler.routeMethod, handler.routePath = routeMethod, routePath
			routeMethod = ""
		}
	}
	if s.def == nil && jsTest.MatchString(text) {
		return // the calls inside the test are kept
	}
	c := w.addCall(n, w.expression(fun, s), text, s)
	w.jsRequestParts(c, arguments, s)
	if routeMethod != "" { // the handler is written in place, so it has no name
		c.routeMethod, c.routePath = routeMethod, routePath
	}
}

// jsString returns the text inside a quoted string, or "".
func jsString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 || !strings.Contains("'\"`", s[:1]) || s[len(s)-1] != s[0] {
		return ""
	}
	return s[1 : len(s)-1]
}

func (w *walker) jsImport(n *ts.Node) {
	module := jsString(w.text(n.ChildByFieldName("source")))
	if module == "" {
		return
	}
	add := func(name, alias string) {
		w.file.imports = append(w.file.imports, importing{module: module, name: name, alias: alias, line: line(n)})
	}
	add("", "")
	for _, clause := range named(n) {
		if clause.Kind() != "import_clause" {
			continue
		}
		for _, c := range named(&clause) {
			switch c.Kind() {
			case "identifier":
				add("default", w.text(&c))
			case "namespace_import":
				add("", w.text(c.NamedChild(0)))
			case "named_imports":
				for _, i := range named(&c) {
					name, alias := w.text(i.ChildByFieldName("name")), w.text(i.ChildByFieldName("alias"))
					if alias == "" {
						alias = name
					}
					add(name, alias)
				}
			}
		}
	}
}

func (w *walker) jsExport(n *ts.Node, s scope) {
	module := jsString(w.text(n.ChildByFieldName("source")))
	if module != "" {
		w.file.imports = append(w.file.imports, importing{module: module, line: line(n)})
	}
	list := false
	for _, c := range named(n) {
		if c.Kind() != "export_clause" {
			continue
		}
		list = true
		for _, e := range named(&c) {
			name, alias := w.text(e.ChildByFieldName("name")), w.text(e.ChildByFieldName("alias"))
			if alias == "" {
				alias = name
			}
			if module == "" {
				w.file.exports[alias] = name
			} else {
				w.file.imports = append(w.file.imports, importing{module: module, name: name, alias: alias, line: line(n), export: true})
			}
		}
	}
	if module != "" {
		if !list {
			w.file.imports = append(w.file.imports, importing{module: module, name: "*", line: line(n), export: true})
		}
		return
	}
	if !strings.HasPrefix(w.short(n, maxCondition), "export default") {
		w.visitAll(n, s)
		return
	}
	value := n.ChildByFieldName("value")
	if value == nil {
		value = n.ChildByFieldName("declaration")
	}
	if value == nil {
		return
	}
	name := w.text(value.ChildByFieldName("name"))
	switch {
	case value.Kind() == "identifier":
		w.file.exports["default"] = w.text(value)
	case isJSFunction(value) && name == "":
		w.jsFunction(n, value, s, "default", "function")
	case isJSFunction(value):
		w.file.exports["default"] = name
		w.jsFunction(value, value, s, name, "function")
	default:
		if name != "" {
			w.file.exports["default"] = name
		}
		w.visit(value, s)
	}
}

// jsFunction records the function at value. n is the code that gives it a name.
func (w *walker) jsFunction(n, value *ts.Node, s scope, name, kind string) {
	if name == "" {
		name = "default" // only "export default function() {}" has no name
	}
	body := value.ChildByFieldName("body")
	d := w.addDef(n, body, s, name, kind)
	d.returns = []*expr{w.typed(value.ChildByFieldName("return_type"))}
	d.params = w.jsParamNames(value)
	inner := s.inside(d)
	if s.class != nil {
		inner.vars["this"] = wrap(exprValue, "", &expr{kind: exprName, name: s.class.qualified})
		inner.vars["super"] = &expr{kind: exprSuper, name: s.class.qualified}
	}
	w.jsParameters(value, inner)
	w.jsReturnText(d, body, inner)
	w.visit(body, inner)
}

func (w *walker) jsParameters(n *ts.Node, s scope) {
	if p := n.ChildByFieldName("parameter"); p != nil { // x => ...
		w.hide(p, s)
	}
	for _, p := range named(n.ChildByFieldName("parameters")) {
		name, value := &p, unknown
		switch p.Kind() {
		case "required_parameter", "optional_parameter":
			name, value = p.ChildByFieldName("pattern"), w.typed(p.ChildByFieldName("type"))
		case "assignment_pattern":
			name = p.ChildByFieldName("left")
		}
		if name == nil {
			continue
		}
		w.hide(name, s)
		if name.Kind() == "identifier" {
			s.vars[w.text(name)] = value
		}
	}
}

func (w *walker) jsVariable(n *ts.Node, s scope) {
	name, value := n.ChildByFieldName("name"), n.ChildByFieldName("value")
	if name == nil {
		return
	}
	if value != nil && name.Kind() == "identifier" {
		if isJSFunction(value) {
			w.jsFunction(n, value, s, w.text(name), "function")
			return
		}
		if value.Kind() == "class" {
			w.visit(value, s)
			return
		}
	}
	if value != nil && value.Kind() == "call_expression" && w.text(value.ChildByFieldName("function")) == "require" {
		if module := jsString(strings.Trim(w.text(value.ChildByFieldName("arguments")), "()")); module != "" {
			w.jsRequire(name, module)
			return
		}
	}
	w.visit(value, s)
	w.hide(name, s)
	if name.Kind() == "identifier" {
		if text := w.jsText(value, s, 0); text != "" { // an address kept for later
			s.vars[w.text(name)] = &expr{kind: exprString, name: text}
		} else if t := n.ChildByFieldName("type"); t != nil {
			s.vars[w.text(name)] = w.typed(t)
		} else {
			s.vars[w.text(name)] = w.expression(value, s)
		}
	}
}

// jsRequire handles const x = require("y") and const {a, b: c} = require("y").
func (w *walker) jsRequire(name *ts.Node, module string) {
	add := func(imported, alias string) {
		w.file.imports = append(w.file.imports, importing{module: module, name: imported, alias: alias, line: line(name)})
	}
	if name.Kind() == "identifier" {
		add("", w.text(name))
		return
	}
	add("", "")
	for _, p := range named(name) {
		switch p.Kind() {
		case "shorthand_property_identifier_pattern":
			add(w.text(&p), w.text(&p))
		case "pair_pattern":
			add(w.text(p.ChildByFieldName("key")), w.text(p.ChildByFieldName("value")))
		}
	}
}

func (w *walker) jsAssignment(n *ts.Node, s scope) {
	left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
	text := w.text(left)
	if object, name, ok := cutLast(text, "."); ok && right != nil {
		switch {
		case text == "module.exports" && right.Kind() == "identifier":
			w.file.exports["default"] = w.text(right)
		case (object == "exports" || object == "module.exports") && right.Kind() == "identifier":
			w.file.exports[name] = w.text(right)
		case (object == "exports" || object == "module.exports" || text == "module.exports") && isJSFunction(right):
			if text == "module.exports" {
				name = "default"
			}
			w.jsFunction(n, right, s, name, "function")
			return
		case strings.HasSuffix(object, ".prototype") && isJSFunction(right): // classes before ES6
			outer := s
			outer.class = &def{qualified: strings.TrimSuffix(object, ".prototype")}
			w.jsFunction(n, right, outer, name, "method")
			return
		case object == "this" && s.def != nil:
			if class := w.file.byName[s.def.owner]; class != nil && class.fields[name] == nil {
				class.fields[name] = w.expression(right, s)
			}
		}
	}
	w.visit(left, s)
	w.visit(right, s)
}

func cutLast(s, separator string) (before, after string, found bool) {
	if i := strings.LastIndex(s, separator); i >= 0 {
		return s[:i], s[i+len(separator):], true
	}
	return s, "", false
}

func (w *walker) jsInterface(n *ts.Node, s scope) {
	body := n.ChildByFieldName("body")
	d := w.addDef(n, body, s, w.text(n.ChildByFieldName("name")), "interface")
	for _, m := range named(body) {
		name := w.text(m.ChildByFieldName("name"))
		switch m.Kind() {
		case "property_signature":
			d.fields[name] = w.typed(m.ChildByFieldName("type"))
		case "method_signature":
			method := w.addDef(&m, nil, scope{class: d}, name, "method")
			method.returns = []*expr{w.typed(m.ChildByFieldName("return_type"))}
		}
	}
}

func (w *walker) jsClass(n *ts.Node, s scope) {
	name, body := w.text(n.ChildByFieldName("name")), n.ChildByFieldName("body")
	if p := n.Parent(); name == "" && p != nil && p.Kind() == "variable_declarator" {
		name = w.text(p.ChildByFieldName("name"))
	}
	if name == "" {
		name = "default"
	}
	d := w.addDef(n, body, s, name, "class")
	decorators := fields(n, "decorator")
	if p := n.Parent(); p != nil && p.Kind() == "export_statement" {
		decorators = append(fields(p, "decorator"), decorators...)
	}
	for _, c := range decorators {
		if name, address, ok := w.decoratorCall(&c); ok && name == "Controller" { // NestJS
			d.httpPath = address
		}
	}
	for _, heritage := range named(n) {
		if heritage.Kind() != "class_heritage" {
			continue
		}
		for _, h := range named(&heritage) {
			switch h.Kind() {
			case "extends_clause": // TypeScript
				d.bases = append(d.bases, w.expression(h.ChildByFieldName("value"), s))
			case "implements_clause":
			default:
				d.bases = append(d.bases, w.expression(&h, s))
			}
		}
	}
	// Fields first, because a method may come before the field it uses.
	for _, m := range named(body) {
		name := w.text(m.ChildByFieldName("name"))
		switch {
		case m.Kind() == "public_field_definition":
			d.fields[name] = w.typed(m.ChildByFieldName("type"))
		case m.Kind() == "method_definition" && name == "constructor":
			for _, p := range named(m.ChildByFieldName("parameters")) { // constructor(private name: Type)
				if first := p.NamedChild(0); first != nil && first.Kind() == "accessibility_modifier" {
					d.fields[w.text(p.ChildByFieldName("pattern"))] = w.typed(p.ChildByFieldName("type"))
				}
			}
		}
	}
	members := s
	members.class = d
	method, address := "", ""
	for _, m := range named(body) {
		value := m.ChildByFieldName("value")
		field := w.text(m.ChildByFieldName("name")) + w.text(m.ChildByFieldName("property")) // TypeScript or JavaScript
		switch {
		case m.Kind() == "decorator":
			if name, text, ok := w.decoratorCall(&m); ok && nestRoute[name] != "" {
				method, address = nestRoute[name], text
			}
			w.visit(&m, s)
		case m.Kind() == "method_definition":
			before := len(w.file.defs)
			w.jsFunction(&m, &m, members, field, "method")
			if method != "" && len(w.file.defs) > before {
				w.file.defs[before].http, w.file.defs[before].httpPath = method, address
			}
			method, address = "", ""
		case isJSFunction(value):
			w.jsFunction(&m, value, members, field, "method")
		case value != nil:
			if e := d.fields[field]; e == nil || e.kind == exprUnknown {
				d.fields[field] = w.expression(value, s)
			}
			w.visit(value, s)
		default:
			w.visit(&m, s)
		}
	}
}
