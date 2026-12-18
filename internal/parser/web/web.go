// Package web reads what HTML, CSS and SVG files load and which pages they link
// to. It reads the text with patterns, not a full parser: it finds the
// addresses in tags, @import and url(), which is what these links are made of.
package web

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Links is a link from a page to another page, as with <a href>. What a page
// loads to show itself, such as a script or a style sheet, is store.Imports.
const Links store.Relation = "LINKS"

const levelLinks = 1 // only the file and its links

// Language returns the language of a file that this package reads, or "".
func Language(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".svg":
		return "svg"
	}
	return ""
}

var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	tag         = regexp.MustCompile(`(?i)<([a-z][a-z0-9-]*)\b([^>]*)>`)
	attribute   = regexp.MustCompile(`(?i)\b(src|href|xlink:href|data|poster|srcset|rel)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	style       = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`)
	cssImport   = regexp.MustCompile(`(?i)@import\s+(?:url\(\s*)?["']?([^"')\s;]+)`)
	cssURL      = regexp.MustCompile(`(?i)url\(\s*["']?([^"')]+?)["']?\s*\)`)
	scheme      = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// Parse returns the graph of one file: its node, and an edge for each file it
// loads or links to. The targets are files in the same folder tree; the caller
// may drop those that don't exist. fileKey makes the key of a file's node from
// its path.
func Parse(repo, name, source string, fileKey func(string) string) store.FileGraph {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	language := Language(name)
	p := &parser{dir: path.Dir(name), fileKey: fileKey, root: fileKey(name), seen: map[string]bool{}}
	p.graph = store.FileGraph{
		File: store.File{Repo: repo, Path: name, Language: language, Level: levelLinks},
		Nodes: []store.Node{{
			Key: p.root, Kind: "file", Name: path.Base(name), QualifiedName: name, Signature: name,
			StartLine: 1, EndLine: lineCount(source),
		}},
	}
	if language == "css" {
		p.css(blank(source, cssComment), 0)
		return p.graph
	}
	text := blank(source, htmlComment)
	for _, m := range tag.FindAllStringSubmatchIndex(text, -1) {
		p.tag(strings.ToLower(text[m[2]:m[3]]), text[m[4]:m[5]], lineAt(text, m[0]))
	}
	for _, m := range style.FindAllStringSubmatchIndex(text, -1) {
		p.css(blank(text[m[2]:m[3]], cssComment), lineAt(text, m[2])-1)
	}
	return p.graph
}

type parser struct {
	dir, root string
	fileKey   func(string) string
	graph     store.FileGraph
	seen      map[string]bool
}

// tag adds what one tag loads or links to.
func (p *parser) tag(name, attributes string, line int) {
	values := map[string]string{}
	for _, m := range attribute.FindAllStringSubmatch(attributes, -1) {
		values[strings.ToLower(m[1])] = m[2] + m[3] + m[4]
	}
	relation := store.Imports
	switch name {
	case "a", "area":
		relation = Links
	case "link":
		// A link to a style sheet, an icon or a script is loaded with the page;
		// others, such as "next" or "canonical", point to another page.
		relation = Links
		for rel := range strings.FieldsSeq(strings.ToLower(values["rel"])) {
			switch rel {
			case "stylesheet", "icon", "apple-touch-icon", "preload", "modulepreload", "prefetch", "manifest", "mask-icon":
				relation = store.Imports
			}
		}
	}
	for _, key := range []string{"src", "href", "xlink:href", "data", "poster"} {
		if value, ok := values[key]; ok {
			p.add(relation, value, line)
		}
	}
	if set, ok := values["srcset"]; ok {
		for part := range strings.SplitSeq(set, ",") {
			if fields := strings.Fields(part); len(fields) > 0 {
				p.add(store.Imports, fields[0], line)
			}
		}
	}
}

// css adds what a style sheet loads. Lines are counted from after.
func (p *parser) css(text string, after int) {
	imported := map[int]bool{}
	for _, m := range cssImport.FindAllStringSubmatchIndex(text, -1) {
		p.add(store.Imports, text[m[2]:m[3]], after+lineAt(text, m[0]))
		imported[m[2]] = true
	}
	for _, m := range cssURL.FindAllStringSubmatchIndex(text, -1) {
		if !imported[m[2]] { // @import url(x) is already there
			p.add(store.Imports, text[m[2]:m[3]], after+lineAt(text, m[0]))
		}
	}
}

// add links the file to the file at address, if it is one in this folder tree.
func (p *parser) add(relation store.Relation, address string, line int) {
	target, sure, ok := resolve(p.dir, address)
	if !ok {
		return
	}
	id := string(relation) + "\x00" + target
	if p.seen[id] {
		return
	}
	p.seen[id] = true
	e := store.Edge{Source: p.root, Relation: relation, Target: p.fileKey(target), Seq: len(p.graph.Edges) + 1, Line: line, Method: "syntax"}
	if !sure {
		e.Certainty, e.Method = store.Possible, "guessed: an address from the top of the site, or a folder's index.html"
	}
	p.graph.Edges = append(p.graph.Edges, e)
}

// resolve turns an address in a file of folder dir into the path of a file. It
// says whether the path is sure, and returns false for addresses on the web,
// data, anchors and addresses that a program fills in.
func resolve(dir, address string) (target string, sure, ok bool) {
	address = strings.TrimSpace(address)
	if address == "" || strings.HasPrefix(address, "#") || strings.HasPrefix(address, "//") || scheme.MatchString(address) ||
		strings.ContainsAny(address, "{}<>$`") {
		return "", false, false
	}
	address, _, _ = strings.Cut(address, "#")
	address, _, _ = strings.Cut(address, "?")
	if decoded, err := url.PathUnescape(address); err == nil {
		address = decoded
	}
	sure = true
	if strings.HasPrefix(address, "/") {
		target, sure = path.Clean(strings.TrimLeft(address, "/")), false
	} else {
		target = path.Join(dir, address)
	}
	if address == "" || strings.HasSuffix(address, "/") || target == "." {
		target, sure = path.Join(target, "index.html"), false
	}
	if target == ".." || strings.HasPrefix(target, "../") {
		return "", false, false
	}
	return target, sure, true
}

// blank replaces what pattern finds with spaces, keeping the line breaks, so
// that line numbers stay right.
func blank(text string, pattern *regexp.Regexp) string {
	return pattern.ReplaceAllStringFunc(text, func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, s)
	})
}

func lineAt(text string, offset int) int { return strings.Count(text[:offset], "\n") + 1 }

// lineCount counts the lines of a text, as an editor shows them.
func lineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}
