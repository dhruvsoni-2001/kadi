package code

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const (
	maxNesting   = 2000 // deeper code is skipped, so that odd files can't use up the stack
	maxCondition = 80
	maxSignature = 300
	maxDoc       = 2000
)

// scope is the state of the walk at one place in the code.
type scope struct {
	def       *def // the function around it
	class     *def // the class, if this is directly inside one
	condition string
	inLoop    bool
	timing    store.Timing
	vars      map[string]*expr // local names and what they hold
	nesting   int
}

type walker struct {
	file      *File
	source    []byte
	fileCalls int
	deferred  map[*def][]*call
}

func (w *walker) start(root *ts.Node) {
	w.file.vars = map[string]*expr{}
	w.visit(root, scope{timing: store.Now, vars: w.file.vars})
	// Deferred calls run when the function ends, the last one first.
	for d, calls := range w.deferred {
		for _, c := range slices.Backward(calls) {
			c.seq = w.next(d)
		}
	}
}

func (w *walker) next(d *def) int {
	if d == nil {
		w.fileCalls++
		return w.fileCalls
	}
	d.calls++
	return d.calls
}

func (w *walker) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(w.source)
}

// short returns the text of n on one line.
func (w *walker) short(n *ts.Node, limit int) string {
	if n == nil {
		return ""
	}
	start, end := n.StartByte(), n.EndByte()
	return oneLine(string(w.source[start:min(end, start+uint(limit)*4)]), limit)
}

func oneLine(s string, limit int) string {
	s = strings.ToValidUTF8(strings.Join(strings.Fields(s), " "), "")
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit-1]) + "…"
	}
	return s
}

func children(n *ts.Node) []ts.Node {
	if n == nil || n.ChildCount() == 0 {
		return nil
	}
	cursor := n.Walk()
	defer cursor.Close()
	return n.Children(cursor)
}

func named(n *ts.Node) []ts.Node {
	if n == nil || n.NamedChildCount() == 0 {
		return nil
	}
	cursor := n.Walk()
	defer cursor.Close()
	return n.NamedChildren(cursor)
}

func fields(n *ts.Node, name string) []ts.Node {
	cursor := n.Walk()
	defer cursor.Close()
	return n.ChildrenByFieldName(name, cursor)
}

func same(a, b *ts.Node) bool { return a != nil && b != nil && a.Id() == b.Id() }

func line(n *ts.Node) int { return int(n.StartPosition().Row) + 1 }

func (w *walker) visitAll(n *ts.Node, s scope) {
	for _, c := range children(n) {
		w.visit(&c, s)
	}
}

// visit walks the code in the order it runs, as far as the text shows that.
func (w *walker) visit(n *ts.Node, s scope) {
	if n == nil || !n.IsNamed() || s.nesting > maxNesting {
		return
	}
	s.nesting++
	switch n.Kind() {
	case "comment":
		return
	case "if_statement":
		s.vars = maps.Clone(s.vars)
		w.visit(n.ChildByFieldName("initializer"), s)
		condition := n.ChildByFieldName("condition")
		w.visit(condition, s)
		w.visit(n.ChildByFieldName("consequence"), s.when(w.condition(condition)))
		otherwise := s.when(not(w.condition(condition)))
		for _, a := range fields(n, "alternative") {
			if a.Kind() != "elif_clause" {
				w.visit(&a, otherwise)
				continue
			}
			condition := a.ChildByFieldName("condition")
			w.visit(condition, otherwise)
			w.visit(a.ChildByFieldName("consequence"), otherwise.when(w.condition(condition)))
			otherwise = otherwise.when(not(w.condition(condition)))
		}
		return
	case "ternary_expression", "conditional_expression":
		condition, yes, no := n.ChildByFieldName("condition"), n.ChildByFieldName("consequence"), n.ChildByFieldName("alternative")
		if parts := named(n); condition == nil && len(parts) == 3 { // Python: yes if condition else no
			yes, condition, no = &parts[0], &parts[1], &parts[2]
		}
		w.visit(condition, s)
		w.visit(yes, s.when(w.condition(condition)))
		w.visit(no, s.when(not(w.condition(condition))))
		return
	case "binary_expression", "boolean_operator":
		left := n.ChildByFieldName("left")
		w.visit(left, s)
		switch w.text(n.ChildByFieldName("operator")) {
		case "&&", "and":
			s = s.when(w.condition(left))
		case "||", "or":
			s = s.when(not(w.condition(left)))
		case "??":
			s = s.when(w.condition(left) + " is missing")
		}
		w.visit(n.ChildByFieldName("right"), s)
		return
	case "for_statement", "for_in_statement", "while_statement", "do_statement":
		s.vars = maps.Clone(s.vars)
		w.visitLoop(n, s)
		return
	case "expression_switch_statement", "type_switch_statement", "select_statement", "switch_statement", "match_statement":
		s.vars = maps.Clone(s.vars)
		w.visitSwitch(n, s)
		return
	case "catch_clause", "except_clause", "except_group_clause":
		w.visitAll(n, s.when("an error is caught"))
		return
	}
	switch w.file.Language {
	case "go":
		w.visitGo(n, s)
	case "python":
		w.visitPython(n, s)
	case "c", "cpp":
		w.visitC(n, s)
	case "java":
		w.visitJava(n, s)
	default:
		w.visitJS(n, s)
	}
}

func (w *walker) visitLoop(n *ts.Node, s scope) {
	loop := s
	loop.inLoop = true
	body, condition := n.ChildByFieldName("body"), n.ChildByFieldName("condition")
	if n.Kind() == "do_statement" {
		w.visit(body, loop)
		w.visit(condition, loop)
		return
	}
	// In "for x in items" and "for a; b; c", items and a run once. The last part,
	// c, runs after the body.
	after, otherwise := n.ChildByFieldName("increment"), n.ChildByFieldName("alternative")
	if after == nil {
		after = n.ChildByFieldName("update") // C and C++
	}
	left := n.ChildByFieldName("left")
	for _, c := range children(n) {
		switch {
		case same(&c, body), same(&c, after), same(&c, otherwise), same(&c, left):
		case same(&c, condition):
			w.visit(&c, loop)
		case c.Kind() == "for_clause": // Go
			w.visit(c.ChildByFieldName("initializer"), s)
			w.visit(c.ChildByFieldName("condition"), loop)
			after = c.ChildByFieldName("update")
		case c.Kind() == "range_clause": // Go
			w.visit(c.ChildByFieldName("right"), s)
			left = c.ChildByFieldName("left")
		default:
			w.visit(&c, s)
		}
	}
	if left != nil {
		w.hide(left, s)
	}
	w.visit(body, loop)
	w.visit(after, loop)
	w.visit(otherwise, s)
}

func (w *walker) visitSwitch(n *ts.Node, s scope) {
	for _, c := range children(n) {
		switch c.Kind() {
		case "switch_body", "block":
			w.visitSwitch(&c, s)
		case "expression_case", "type_case", "communication_case", "switch_case", "case_clause":
			label := c.ChildByFieldName("value")
			if label == nil {
				label = c.NamedChild(0)
			}
			w.visitAll(&c, s.when("case "+w.short(label, maxCondition)))
		case "default_case", "switch_default":
			w.visitAll(&c, s.when("no other case matches"))
		default:
			w.visit(&c, s)
		}
	}
}

// hide marks every name in a pattern such as {a, b} as local and unknown.
func (w *walker) hide(n *ts.Node, s scope) {
	switch n.Kind() {
	case "identifier", "shorthand_property_identifier_pattern":
		s.vars[w.text(n)] = unknown
		return
	}
	for _, c := range named(n) {
		w.hide(&c, s)
	}
}

func (s scope) when(condition string) scope {
	if s.condition != "" {
		condition = oneLine(s.condition+" and "+condition, 3*maxCondition)
	}
	s.condition = condition
	return s
}

func (w *walker) condition(n *ts.Node) string {
	text := w.short(n, maxCondition)
	if n != nil && (n.Kind() == "parenthesized_expression" || n.Kind() == "condition_clause") {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "("), ")")
	}
	return text
}

func not(condition string) string { return "not (" + condition + ")" }

// addDef records a definition. Its signature ends where body starts.
func (w *walker) addDef(n, body *ts.Node, s scope, name, kind string) *def {
	d := &def{
		file: w.file, qualified: name, name: name, kind: kind,
		start: line(n), end: int(n.EndPosition().Row) + 1, fields: map[string]*expr{},
	}
	if s.class != nil {
		d.owner = s.class.qualified
		d.qualified = d.owner + "." + name
	} else if s.def != nil {
		d.qualified = s.def.qualified + "." + name
	}
	for base, i := d.qualified, 2; w.file.byName[d.qualified] != nil; i++ {
		d.qualified = base + "~" + strconv.Itoa(i)
	}
	w.file.byName[d.qualified] = d
	w.file.defs = append(w.file.defs, d)

	start, end := n.StartByte(), n.EndByte()
	if body != nil {
		end = body.StartByte()
	}
	signature := oneLine(string(w.source[start:min(end, start+maxSignature*4)]), maxSignature)
	d.signature = strings.TrimRight(signature, " {:=>")
	d.doc = w.comment(n)
	return d
}

// comment returns the comments directly above n.
func (w *walker) comment(n *ts.Node) string {
	for p := n.Parent(); p != nil && slices.Contains([]string{"export_statement", "decorated_definition",
		"type_declaration", "lexical_declaration", "variable_declaration", "template_declaration"}, p.Kind()); p = n.Parent() {
		n = p
	}
	var comments []string
	row := n.StartPosition().Row
	first := n.PrevSibling()
	for first != nil && first.Kind() == "decorator" { // TypeScript: the comment comes before @Decorator()
		row = first.StartPosition().Row
		first = first.PrevSibling()
	}
	for c := first; c != nil && isComment(c) && c.EndPosition().Row+1 >= row && len(comments) < 100; c = c.PrevSibling() {
		// A comment after code belongs to that code.
		if p := c.PrevSibling(); p != nil && !isComment(p) && p.EndPosition().Row == c.StartPosition().Row {
			break
		}
		comments = append(comments, w.text(c))
		row = c.StartPosition().Row
	}
	slices.Reverse(comments)
	return cleanDoc(strings.Join(comments, "\n"), "/*# \t\r")
}

// isComment says if n is a comment; Java has two kinds.
func isComment(n *ts.Node) bool {
	switch n.Kind() {
	case "comment", "line_comment", "block_comment":
		return true
	}
	return false
}

// cleanDoc removes the given characters from both ends of every line.
func cleanDoc(doc, marks string) string {
	lines := strings.Split(doc, "\n")
	for i, l := range lines {
		lines[i] = strings.Trim(l, marks)
	}
	doc = strings.TrimSpace(strings.Join(lines, "\n"))
	if len(doc) > maxDoc {
		doc = strings.ToValidUTF8(doc[:maxDoc], "") + "…"
	}
	return doc
}

// inside returns the scope for the body of d.
func (s scope) inside(d *def) scope {
	return scope{def: d, timing: store.Now, vars: maps.Clone(s.vars), nesting: s.nesting}
}

// closure returns the scope for the body of a function without a name.
func (s scope) closure(timing store.Timing) scope {
	s.vars = maps.Clone(s.vars)
	s.timing = timing
	return s
}

func (w *walker) addCall(n *ts.Node, fun *expr, text string, s scope) *call {
	c := &call{
		from: s.def, fun: fun, text: oneLine(text, maxCondition), line: line(n), column: int(n.StartPosition().Column) + 1,
		condition: s.condition, inLoop: s.inLoop, timing: s.timing,
	}
	if c.timing == store.Deferred {
		w.deferred[s.def] = append(w.deferred[s.def], c)
	} else {
		c.seq = w.next(s.def)
	}
	w.file.calls = append(w.file.calls, c)
	return c
}

// arguments visits the arguments of a call and notes functions passed by name.
func (w *walker) arguments(n *ts.Node, s scope) {
	for _, a := range named(n) {
		w.visit(&a, s)
		switch a.Kind() {
		case "identifier", "selector_expression", "member_expression", "attribute":
			if e := w.expression(&a, s); e.kind == exprName || e.kind == exprField {
				s := s
				s.timing = store.Callback
				w.addCall(&a, e, w.text(&a), s).reference = true
			}
		}
	}
}

func (s scope) variable(name string) *expr {
	if e, ok := s.vars[name]; ok {
		return e
	}
	return &expr{kind: exprName, name: name}
}

func (w *walker) expression(n *ts.Node, s scope) *expr {
	if n == nil {
		return unknown
	}
	field := func(object, name string) *expr {
		return wrap(exprField, w.text(n.ChildByFieldName(name)), w.expression(n.ChildByFieldName(object), s))
	}
	switch n.Kind() {
	case "identifier", "this", "super":
		return s.variable(w.text(n))
	case "selector_expression":
		return field("operand", "field")
	case "field_access": // Java: x.name
		return field("object", "field")
	case "method_invocation": // Java: x.name(), as part of a longer expression
		name := n.ChildByFieldName("name")
		if object := n.ChildByFieldName("object"); object != nil {
			return wrap(exprCall, "", wrap(exprField, w.text(name), w.expression(object, s)))
		}
		return wrap(exprCall, "", s.variable(w.text(name)))
	case "object_creation_expression": // Java: new Order()
		return wrap(exprValue, "", w.javaTypeName(n.ChildByFieldName("type")))
	case "field_expression": // C and C++: x.name, x->name
		return field("argument", "field")
	case "qualified_identifier": // C++: a::b::name, which Tree-sitter nests as a::(b::name)
		return w.cScoped(n, w.expression(n.ChildByFieldName("scope"), s))
	case "namespace_identifier", "type_identifier":
		if w.file.Language == "c" || w.file.Language == "cpp" {
			return s.variable(w.text(n))
		}
	case "template_function", "template_type": // name<T>
		return w.expression(n.ChildByFieldName("name"), s)
	case "pointer_expression": // *p and &x
		return w.expression(n.ChildByFieldName("argument"), s)
	case "member_expression":
		return field("object", "property")
	case "attribute":
		return field("object", "attribute")
	case "call_expression", "call":
		f := n.ChildByFieldName("function")
		if w.file.Language == "python" && w.text(f) == "super" {
			return s.variable("super")
		}
		return wrap(exprCall, "", w.expression(f, s))
	case "new_expression":
		if t := n.ChildByFieldName("type"); t != nil { // C++
			return wrap(exprValue, "", w.cTypeName(t))
		}
		return wrap(exprValue, "", w.expression(n.ChildByFieldName("constructor"), s))
	case "composite_literal", "type_assertion_expression":
		return w.typed(n.ChildByFieldName("type"))
	case "as_expression", "satisfies_expression":
		if parts := named(n); len(parts) == 2 {
			return w.typed(&parts[1])
		}
	case "unary_expression":
		return w.expression(n.ChildByFieldName("operand"), s)
	case "parenthesized_expression", "await_expression", "await", "non_null_expression":
		return w.expression(n.NamedChild(0), s)
	case "index_expression": // a generic function: name[T]
		if e := w.expression(n.ChildByFieldName("operand"), s); e.kind == exprName {
			return e
		}
	}
	return unknown
}

// typed returns a value of the type written at n.
func (w *walker) typed(n *ts.Node) *expr {
	if n == nil {
		return unknown
	}
	value := func(name string) *expr { return wrap(exprValue, "", &expr{kind: exprName, name: name}) }
	switch n.Kind() {
	case "type_identifier", "identifier":
		return value(w.text(n))
	case "qualified_type", "attribute", "nested_type_identifier", "member_expression": // package.Type
		if parts := named(n); len(parts) == 2 {
			return wrap(exprValue, "", wrap(exprField, w.text(&parts[1]), &expr{kind: exprName, name: w.text(&parts[0])}))
		}
	case "generic_type":
		parts := named(n)
		if len(parts) == 2 && w.text(&parts[0]) == "Promise" { // nearly always awaited
			return w.typed(parts[1].NamedChild(0))
		}
		if len(parts) > 0 {
			return w.typed(&parts[0])
		}
	case "pointer_type", "parenthesized_type", "type_annotation", "type", "type_elem":
		return w.typed(n.NamedChild(0))
	case "scoped_type_identifier": // Java: a.b.C
		if t := w.javaTypeName(n); t.kind != exprUnknown {
			return wrap(exprValue, "", t)
		}
	case "qualified_identifier", "template_type", "struct_specifier", "class_specifier", "union_specifier": // C and C++
		if t := w.cTypeName(n); t.kind != exprUnknown {
			return wrap(exprValue, "", t)
		}
	case "union_type": // T | null
		for _, t := range named(n) {
			if e := w.typed(&t); e.kind != exprUnknown {
				return e
			}
		}
	case "string": // Python: a type in quotes
		if name := strings.Trim(w.text(n), `"'`); isIdentifier(name) {
			return value(name)
		}
	}
	return unknown
}

func isIdentifier(s string) bool {
	for i, r := range s {
		if r != '_' && r != '$' && !unicode.IsLetter(r) && (i == 0 || !unicode.IsDigit(r)) {
			return false
		}
	}
	return s != ""
}

// assign notes what the names on the left of an assignment hold.
func (w *walker) assign(left, right []ts.Node, s scope) {
	values := make([]*expr, len(left))
	for i := range left {
		values[i] = unknown
		if len(right) == len(left) {
			values[i] = w.expression(&right[i], s)
		} else if len(right) == 1 {
			e := *w.expression(&right[0], s)
			if e.kind == exprCall {
				e.index = i
				values[i] = &e
			} else if i == 0 { // v, ok := x.(T)
				values[i] = &e
			}
		}
	}
	for i, l := range left {
		if l.Kind() == "identifier" {
			s.vars[w.text(&l)] = values[i]
		}
	}
}
