package code

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Web routes and the requests that reach them. A route is a node of its own,
// such as "POST /auth/login", that calls the function that handles it. A
// request in the code, such as fetch("/api/auth/login") or a call to a
// function that passes its address on to fetch, calls the route with the same
// method and address. The address a program really uses comes from its
// settings, so those links are only possible.

// In an address written in the code, paramMark+"2"+paramMark stands for the
// third parameter of the function around it, and unknownMark for a part that
// is not known.
const (
	paramMark   = "\x01"
	unknownMark = "\x02"
)

var paramText = regexp.MustCompile(paramMark + `\d+` + paramMark)

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}

// nestRoute matches the NestJS decorators that make a method handle a route.
var nestRoute = map[string]string{"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE",
	"Head": "HEAD", "Options": "OPTIONS", "All": "ANY"}

// jsRouteCall finds the method and address in app.get("/path", handler).
var jsRouteCall = regexp.MustCompile("(?i)\\.(get|post|put|patch|delete|all|head|options)\\s*\\(\\s*[\"'`](/[^\"'`]*)")

// pythonRouteCall finds them in @app.get("/path") or @app.route("/path", methods=["POST"]).
var (
	pythonRouteCall = regexp.MustCompile(`\.(route|get|post|put|patch|delete|websocket|api_route)\(\s*[rf]?["']([^"']*)["']`)
	pythonMethods   = regexp.MustCompile(`methods\s*=\s*[\[(]\s*["'](\w+)["']`)
)

// requestFunctions send a request to the address in their first argument.
var requestFunctions = map[string]bool{"fetch": true, "$fetch": true, "ofetch": true, "useFetch": true, "useSWR": true,
	"ky": true, "axios": true, "got": true, "request": true}

// requestMethods are methods that send a request, as in axios.post("/x").
var requestMethods = map[string]string{"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
	"head": "HEAD", "options": "OPTIONS"}

// jsText returns the text of a string that the code builds at n, with marks for
// the parts it can't know. It returns "" if n is not a string.
func (w *walker) jsText(n *ts.Node, s scope, depth int) string {
	if n == nil || depth > 8 {
		return ""
	}
	switch n.Kind() {
	case "string":
		return jsString(w.text(n))
	case "template_string":
		var b strings.Builder
		for _, c := range named(n) {
			switch c.Kind() {
			case "string_fragment", "escape_sequence":
				b.WriteString(w.text(&c))
			case "template_substitution":
				part := w.jsText(c.NamedChild(0), s, depth+1)
				b.WriteString(cmp.Or(part, unknownMark))
			}
		}
		if b.Len() == 0 {
			return ""
		}
		return b.String()
	case "binary_expression":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		switch w.text(n.ChildByFieldName("operator")) {
		case "+":
			l, r := w.jsText(left, s, depth+1), w.jsText(right, s, depth+1)
			if l == "" && r == "" {
				return ""
			}
			return cmp.Or(l, unknownMark) + cmp.Or(r, unknownMark)
		case "??", "||": // process.env.URL ?? "http://localhost/api"
			return cmp.Or(w.jsText(right, s, depth+1), w.jsText(left, s, depth+1))
		}
	case "identifier", "shorthand_property_identifier": // the second as in {method}
		name := w.text(n)
		if s.def != nil {
			if i := slices.Index(s.def.params, name); i >= 0 {
				return paramMark + strconv.Itoa(i) + paramMark
			}
		}
		if e := s.vars[name]; e != nil && e.kind == exprString {
			return e.name
		}
	case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		return w.jsText(n.NamedChild(0), s, depth+1)
	case "call_expression": // base(id, "pages"), where base returns an address
		if d := w.file.byName[w.text(n.ChildByFieldName("function"))]; d != nil && d.returnText != "" {
			var arguments []string
			for _, a := range named(n.ChildByFieldName("arguments")) {
				arguments = append(arguments, w.jsText(&a, s, depth+1))
			}
			return fill(d.returnText, arguments)
		}
	}
	return ""
}

// jsReturnText notes the address that a function returns, if it builds one
// from its parameters, as (id) => `/tasks/${id}` does.
func (w *walker) jsReturnText(d *def, body *ts.Node, s scope) {
	if body == nil {
		return
	}
	if body.Kind() == "statement_block" {
		if body.NamedChildCount() != 1 || body.NamedChild(0).Kind() != "return_statement" {
			return
		}
		body = body.NamedChild(0).NamedChild(0)
	}
	if text := w.jsText(body, s, 0); strings.Contains(text, paramMark) && looksLikeAddress(strings.TrimPrefix(text, paramMark+"0"+paramMark)) {
		d.returnText = text
	}
}

// jsRequestParts notes the strings passed to a call and a method given as
// {method: "POST"}, in case the call sends a request.
func (w *walker) jsRequestParts(c *call, arguments *ts.Node, s scope) {
	var urls []string
	for i, a := range named(arguments) {
		if text := w.jsText(&a, s, 0); text != "" {
			for len(urls) < i {
				urls = append(urls, "")
			}
			urls = append(urls, text)
		}
		if a.Kind() == "object" {
			for _, p := range named(&a) {
				var value *ts.Node
				switch {
				case p.Kind() == "pair" && strings.Trim(w.text(p.ChildByFieldName("key")), `"'`) == "method":
					value = p.ChildByFieldName("value")
				case p.Kind() == "shorthand_property_identifier" && w.text(&p) == "method": // {method}
					value = &p
				}
				if value == nil {
					continue
				}
				if m := strings.ToUpper(jsString(w.text(value))); httpMethods[m] {
					c.httpMethod = m
				} else if text := w.jsText(value, s, 0); strings.HasPrefix(text, paramMark) {
					c.httpMethod = text // given by the caller
				}
			}
		}
	}
	c.urls = urls
}

// jsParamNames returns the names of the parameters of a function, with "" for
// those that are patterns such as {a, b}.
func (w *walker) jsParamNames(value *ts.Node) []string {
	if p := value.ChildByFieldName("parameter"); p != nil {
		return []string{w.text(p)}
	}
	var names []string
	for _, p := range named(value.ChildByFieldName("parameters")) {
		name := &p
		switch p.Kind() {
		case "required_parameter", "optional_parameter":
			name = p.ChildByFieldName("pattern")
		case "assignment_pattern":
			name = p.ChildByFieldName("left")
		}
		if name != nil && name.Kind() == "identifier" {
			names = append(names, w.text(name))
		} else {
			names = append(names, "")
		}
	}
	return names
}

// decoratorCall returns the name of a decorator such as @Post('login') and its
// first argument, if that is a string.
func (w *walker) decoratorCall(n *ts.Node) (string, string, bool) {
	call := n.NamedChild(0)
	if call == nil {
		return "", "", false
	}
	if call.Kind() == "identifier" { // @Get without brackets
		return w.text(call), "", true
	}
	if call.Kind() != "call_expression" {
		return "", "", false
	}
	name := w.text(call.ChildByFieldName("function"))
	first := call.ChildByFieldName("arguments").NamedChild(0)
	if first == nil {
		return name, "", true
	}
	if first.Kind() == "object" { // @Controller({ path: 'auth' })
		for _, p := range named(first) {
			if p.Kind() == "pair" && w.text(p.ChildByFieldName("key")) == "path" {
				return name, jsString(w.text(p.ChildByFieldName("value"))), true
			}
		}
		return name, "", true
	}
	text := jsString(w.text(first))
	return name, text, first.Kind() == "string" || first.Kind() == "template_string"
}

// route is a web address that the code answers.
type route struct {
	method  string // GET, POST and so on, or ANY
	address string // as written, such as /auth/login/:token
	parts   []string
	handler *def // nil if the handler has no name
	file    *File
	line    int
}

func (r *route) name() string { return r.method + " " + r.address }

func (l *linker) routeKey(r *route) string {
	return FileKey(l.repo, r.file.Path) + "#route " + r.name()
}

// findRoutes collects the routes of every framework that kadi knows.
func (l *linker) findRoutes(files []*File) {
	prefix := ""
	for _, f := range files {
		for _, c := range f.calls {
			if languageGroup(f) == "javascript" && c.fun.kind == exprField && c.fun.name == "setGlobalPrefix" && len(c.urls) > 0 { // NestJS
				prefix = c.urls[0]
			}
		}
	}
	add := func(f *File, method, address string, handler *def, line int) {
		address = "/" + strings.Trim(address, "/")
		parts := routeParts(address)
		if parts == nil {
			return
		}
		r := &route{method: method, address: address, parts: parts, handler: handler, file: f, line: line}
		for _, old := range l.routes {
			if old.file == f && old.name() == r.name() {
				return
			}
		}
		l.routes = append(l.routes, r)
		if handler != nil && handler.entry == "" {
			handler.entry = "route"
		}
	}
	for _, f := range files {
		next := nextRoute(f.Path)
		for _, d := range f.defs {
			switch {
			case d.http != "" && d.owner != "": // NestJS, Spring and JAX-RS
				base, start := "", ""
				if class := f.byName[d.owner]; class != nil {
					base = class.httpPath
				}
				if languageGroup(f) == "javascript" {
					start = prefix
				}
				add(f, d.http, path.Join("/", start, base, d.httpPath), d, d.start)
			case d.http != "": // Python
				add(f, d.http, d.httpPath, d, d.start)
			case next != "" && httpMethods[d.qualified]: // Next.js: export async function POST() in app/x/route.ts
				add(f, d.qualified, next, d, d.start)
			case next != "" && d.qualified == "default" && strings.Contains(f.Path, "pages/api/"):
				add(f, "ANY", next, d, d.start)
			}
		}
		for _, c := range f.calls {
			if c.routeMethod == "" {
				continue
			}
			var handler *def
			if c.reference {
				handler = l.function(f, c)
			}
			add(f, c.routeMethod, c.routePath, handler, c.line)
		}
	}
	slices.SortStableFunc(l.routes, func(a, b *route) int { return cmp.Compare(a.file.Path, b.file.Path) })
}

// nextRoute returns the address that a Next.js file answers, or "".
func nextRoute(name string) string {
	dir, file := path.Split(name)
	stem := strings.TrimSuffix(file, path.Ext(file))
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	switch {
	case stem == "route": // the App Router; the last app folder, as the project may sit in one too
		i := lastIndex(parts, "app")
		if i < 0 {
			return ""
		}
		var address []string
		for _, p := range parts[i+1:] {
			if strings.HasPrefix(p, "(") || strings.HasPrefix(p, "@") || strings.HasPrefix(p, "_") {
				continue // groups, slots and private folders are not in the address
			}
			address = append(address, p)
		}
		return "/" + strings.Join(address, "/")
	case slices.Contains(parts, "pages") && slices.Contains(parts, "api"):
		i := lastIndex(parts, "pages")
		address := parts[i+1:]
		if stem != "index" {
			address = append(slices.Clone(address), stem)
		}
		return "/" + strings.Join(address, "/")
	}
	return ""
}

func lastIndex(list []string, s string) int {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i] == s {
			return i
		}
	}
	return -1
}

// routeParts splits an address into its parts, with * for a part that can be
// anything and ** for any number of parts.
func routeParts(address string) []string {
	if address == "" {
		return nil
	}
	parts := []string{}
	for p := range strings.SplitSeq(strings.Trim(address, "/"), "/") {
		switch {
		case p == "":
		case strings.HasPrefix(p, "[[...") || strings.HasPrefix(p, "[...") || p == "*" || strings.HasSuffix(p, "*") || strings.HasPrefix(p, "{*"):
			parts = append(parts, "**")
		case strings.ContainsAny(p, ":[{<") || strings.Contains(p, paramMark) || strings.Contains(p, unknownMark):
			parts = append(parts, "*")
		default:
			parts = append(parts, p)
		}
	}
	return parts
}

// wrapper is a function that sends a request to an address built from one of
// its parameters, such as backendFetch(path) that calls fetch(base + path).
type wrapper struct {
	address string // with marks for its parameters
	method  string // "" if the caller says
}

// findWrappers finds the functions that pass an address on to a request. A
// function that calls such a function is one too.
func (l *linker) findWrappers(files []*File) {
	for range 4 {
		changed := false
		for _, f := range files {
			if languageGroup(f) != "javascript" {
				continue
			}
			for _, c := range f.calls {
				d := c.from
				if d == nil || d.wrapper != nil {
					continue
				}
				if address, method, ok := l.request(f, c); ok && strings.Contains(address, paramMark) {
					d.wrapper = &wrapper{address: address, method: method}
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

// request returns the address and method that c sends a request to, if it
// does. The method is "" when nothing says which.
func (l *linker) request(f *File, c *call) (string, string, bool) {
	if c.fun == nil {
		return "", "", false
	}
	l.steps = 0
	v := l.eval(f, c.from, c.fun)
	if v.kind == isDef && v.def.wrapper != nil {
		address := fill(v.def.wrapper.address, c.urls)
		method := v.def.wrapper.method
		if strings.HasPrefix(method, paramMark) {
			method = strings.ToUpper(fill(method, c.urls))
			if !httpMethods[method] && !strings.HasPrefix(method, paramMark) {
				method = ""
			}
		}
		return address, cmp.Or(method, c.httpMethod), address != ""
	}
	if v.kind == isDef || len(c.urls) == 0 || c.urls[0] == "" {
		return "", "", false
	}
	address := c.urls[0]
	if !looksLikeAddress(address) {
		return "", "", false
	}
	switch {
	case c.fun.kind == exprName && requestFunctions[c.fun.name]:
		return address, c.httpMethod, true
	case c.fun.kind == exprField && requestMethods[c.fun.name] != "":
		return address, requestMethods[c.fun.name], true
	case c.fun.kind == exprField && requestFunctions[c.fun.name]: // api.request("/x"), window.fetch("/x")
		return address, c.httpMethod, true
	}
	return "", "", false
}

// fill puts the arguments of a call into the parameters of an address.
func fill(address string, arguments []string) string {
	parts := strings.Split(address, paramMark)
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 0 {
			b.WriteString(p)
			continue
		}
		n, _ := strconv.Atoi(p)
		if n < len(arguments) && arguments[n] != "" {
			b.WriteString(arguments[n])
		} else {
			b.WriteString(unknownMark)
		}
	}
	return b.String()
}

// looksLikeAddress says if a string is a web address or the path of one.
func looksLikeAddress(s string) bool {
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return true
	}
	if rest, ok := strings.CutPrefix(s, unknownMark); ok { // ${base}/x
		return strings.HasPrefix(rest, "/")
	}
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// requestParts returns the parts of the path that a request goes to, or nil if
// it can't be matched. A start that is not known, as in ${base}/x, is left out.
// A request to another computer by name, such as https://api.github.com/users,
// goes to some other program, so only this computer's addresses are matched.
func requestParts(address string) []string {
	for _, scheme := range []string{"http://", "https://"} {
		if rest, ok := strings.CutPrefix(address, scheme); ok {
			host, path, _ := strings.Cut(rest, "/")
			if !localHost(host) {
				return nil
			}
			address = "/" + path
		}
	}
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		address = address[:i]
	}
	address = strings.TrimLeft(address, unknownMark)
	// A part that is only partly known, as in /api/v1${path}, may hold any
	// number of parts, so the request can't be matched.
	for p := range strings.SplitSeq(address, "/") {
		if strings.Contains(p, unknownMark) && p != unknownMark || strings.Contains(p, paramMark) {
			return nil
		}
	}
	parts := routeParts(address)
	if parts == nil {
		parts = []string{}
	}
	return parts
}

// localHost says if a host is this computer, or not known from the code.
func localHost(host string) bool {
	if i := strings.LastIndex(host, ":"); i >= 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	switch host {
	case "localhost", "127.0.0.1", "0.0.0.0", "[::1]", "":
		return true
	}
	return strings.Contains(host, unknownMark) || strings.Contains(host, paramMark)
}

// For prefixes that kadi can't see, a route may have up to maxPrefix parts in
// front of the address of a request, such as a base address in the settings,
// and a request up to maxMount parts more than a route, such as where a router
// is mounted. More would link requests to routes of other programs.
const (
	maxPrefix = 2
	maxMount  = 1
)

// matchRoutes returns the routes that a request to address may reach: those
// where the most fixed parts of the address agree, then those with the fewest
// parts in front.
func (l *linker) matchRoutes(address, method string) []*route {
	parts := requestParts(address)
	if parts == nil {
		return nil
	}
	method = cmp.Or(method, "GET")
	type found struct {
		r           *route
		same, extra int
	}
	var list []found
	for _, r := range l.routes {
		if r.method != method && r.method != "ANY" {
			continue
		}
		if same, extra, ok := partsMatch(parts, r.parts); ok {
			list = append(list, found{r, same, extra})
		}
	}
	if len(list) == 0 {
		return nil
	}
	slices.SortStableFunc(list, func(a, b found) int { return cmp.Or(cmp.Compare(b.same, a.same), cmp.Compare(a.extra, b.extra)) })
	var routes []*route
	for _, f := range list {
		if f.same == list[0].same && f.extra == list[0].extra && len(routes) < 3 {
			routes = append(routes, f.r)
		}
	}
	return routes
}

// partsMatch says if a request with these parts reaches a route, how many
// fixed parts agree, and how many parts there were in front, on one side or
// the other. With parts in front, at least one fixed part must agree, so that
// parts that can be anything don't line up by chance.
func partsMatch(request, route []string) (same, extra int, ok bool) {
	best := -1
	for e := range maxPrefix + 1 {
		try := func(request, route []string) {
			if n, ok := partsEqual(request, route); ok && n > best && (e == 0 || n > 0) {
				best, same, extra = n, n, e
			}
		}
		if e <= len(route) {
			try(request, route[e:])
		}
		if e > 0 && e <= maxMount && e <= len(request) {
			try(request[e:], route)
		}
	}
	return same, extra, best >= 0
}

// partsEqual says if the parts agree, and how many fixed parts are the same.
func partsEqual(request, route []string) (int, bool) {
	same := 0
	for i, p := range route {
		if p == "**" {
			return same, true
		}
		if i >= len(request) {
			return 0, false
		}
		switch {
		case p == "*" || request[i] == "*":
		case p == request[i]:
			same++
		default:
			return 0, false
		}
	}
	return same, len(request) == len(route)
}

// routeGraph adds the routes in f to its graph.
func (l *linker) routeGraph(f *File, g *store.FileGraph, add func(string, store.Relation, string, store.Edge)) {
	fileKey := FileKey(l.repo, f.Path)
	for _, r := range l.routes {
		if r.file != f {
			continue
		}
		key := l.routeKey(r)
		n := store.Node{Key: key, Kind: "route", Name: r.name(), QualifiedName: r.name(), Signature: r.name(), StartLine: r.line, EndLine: r.line}
		if r.handler != nil {
			n.StartLine, n.EndLine, n.Doc = r.handler.start, r.handler.end, r.handler.doc
		}
		g.Nodes = append(g.Nodes, n)
		add(fileKey, Defines, key, store.Edge{Line: n.StartLine})
		if r.handler != nil {
			add(key, store.Calls, defKey(l.repo, r.handler), store.Edge{Line: r.handler.start, Timing: store.Now, Certainty: store.Certain, Method: "route"})
		}
	}
}

// requestEdges returns the routes that c sends a request to.
func (l *linker) requestEdges(f *File, c *call) []string {
	if len(l.routes) == 0 || c.reference {
		return nil
	}
	address, method, ok := l.request(f, c)
	if !ok {
		return nil
	}
	// A parameter of the function around it is a part that can be anything,
	// as id is in /tasks/${id}. A path that is a parameter, as in a wrapper,
	// is not matched: requestParts leaves out parts only partly known.
	address = paramText.ReplaceAllString(address, unknownMark)
	if strings.HasPrefix(method, paramMark) {
		method = ""
	}
	var keys []string
	for _, r := range l.matchRoutes(address, method) {
		keys = append(keys, l.routeKey(r))
	}
	return keys
}
