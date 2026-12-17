// Package doc reads Markdown files as a tree of sections. It never uses a
// language model.
package doc

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Relations between documents and what they are about.
const (
	Defines  store.Relation = "DEFINES"
	Mentions store.Relation = "MENTIONS"
)

const (
	// partSize is how much text one node holds at most. Long sections become
	// several parts, so that a search finds the right place in them.
	partSize   = 1500
	maxNameLen = 120
	levelText  = 1
)

// Mention is a name in a document, written as `code`, that may be a function or
// type.
type Mention struct {
	Source string // node key
	Name   string
	Line   int
}

var (
	heading  = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	fence    = regexp.MustCompile("^ {0,3}(```+|~~~+)")
	link     = regexp.MustCompile(`\]\(<?([^)\s>]+)`)
	codeName = regexp.MustCompile("`([A-Za-z_][\\w.]*)(?:\\(\\))?`")
	remote   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z+.-]*:`)
)

// Language returns "markdown" for files that Parse can read, or "".
func Language(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		return "markdown"
	}
	return ""
}

type section struct {
	key   string
	level int
}

// Parse returns the sections of a document, the files it links to, and the
// names in it that may be code. fileKey makes the key of a file's node from its
// path.
func Parse(repo, name, source string, fileKey func(string) string) (store.FileGraph, []Mention) {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	root := fileKey(name)
	p := &parser{
		dir: path.Dir(name), fileKey: fileKey, used: map[string]int{}, seen: map[string]bool{},
		graph: store.FileGraph{
			File: store.File{Repo: repo, Path: name, Language: "markdown", Level: levelText},
			Nodes: []store.Node{{
				Key: root, Kind: "file", Name: path.Base(name), QualifiedName: name, Signature: name, StartLine: 1, EndLine: len(lines),
			}},
		},
	}
	open := []section{{key: root}} // the headings around the current line
	title, start, closing := "", 0, ""
	flush := func(end int) {
		p.add(open, title, lines, start, end)
	}
	for i, l := range lines {
		if m := fence.FindStringSubmatch(l); m != nil {
			switch {
			case closing == "":
				closing = m[1]
			case strings.HasPrefix(m[1], closing):
				closing = ""
			}
		}
		m := heading.FindStringSubmatch(l)
		if closing != "" || m == nil {
			continue
		}
		flush(i)
		level := len(m[1])
		for len(open) > 1 && open[len(open)-1].level >= level {
			open = open[:len(open)-1]
		}
		title, start = cleanTitle(m[2]), i
		key := p.key(root + "#" + p.titles(open) + title)
		open = append(open[:len(open):len(open)], section{key, level})
	}
	flush(len(lines))
	return p.graph, p.mentions
}

type parser struct {
	dir      string
	fileKey  func(string) string
	graph    store.FileGraph
	mentions []Mention
	used     map[string]int
	seen     map[string]bool // links already added, by source and target
	seq      int
}

// titles returns the titles of the sections around a new one, as a path.
func (p *parser) titles(open []section) string {
	if len(open) == 1 {
		return ""
	}
	_, title, _ := strings.Cut(open[len(open)-1].key, "#")
	return title + "/"
}

func (p *parser) key(key string) string {
	p.used[key]++
	if n := p.used[key]; n > 1 {
		return p.key(key + "~" + strconv.Itoa(n))
	}
	return key
}

// cleanTitle leaves the text of a heading without its formatting.
func cleanTitle(s string) string {
	s = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`).ReplaceAllString(s, "$1")
	s = strings.TrimSpace(strings.NewReplacer("`", "", "*", "", "\t", " ").Replace(s))
	if r := []rune(s); len(r) > maxNameLen {
		s = string(r[:maxNameLen])
	}
	if s == "" {
		s = "untitled"
	}
	return s
}

// add stores the lines of one section, start to end, as one or more nodes.
func (p *parser) add(open []section, title string, lines []string, start, end int) {
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end <= start {
		return
	}
	own := open[len(open)-1].key
	parent := p.graph.Nodes[0].Key
	if len(open) > 1 {
		parent = open[len(open)-2].key
	}
	if title == "" { // text before the first heading
		title, own = "Introduction", p.key(parent+"#Introduction")
	}
	for part, from := 1, start; from < end; part++ {
		to, size := from, 0
		for to < end && (to == from || size+len(lines[to]) <= partSize) {
			size += len(lines[to]) + 1
			to++
		}
		key, name := own, title
		if part > 1 {
			key, name = p.key(own+"~part"+strconv.Itoa(part)), title+" (part "+strconv.Itoa(part)+")"
		}
		_, qualified, _ := strings.Cut(key, "#")
		p.graph.Nodes = append(p.graph.Nodes, store.Node{
			Key: key, Kind: "section", Name: name, QualifiedName: qualified,
			Doc: strings.Join(lines[from:to], "\n"), StartLine: from + 1, EndLine: to,
		})
		p.edge(parent, Defines, key, from+1)
		for i := from; i < to; i++ {
			p.links(key, lines[i], i+1)
		}
		parent, from = own, to
	}
}

func (p *parser) edge(source string, relation store.Relation, target string, line int) {
	p.seq++
	p.graph.Edges = append(p.graph.Edges, store.Edge{Source: source, Relation: relation, Target: target, Seq: p.seq, Line: line, Method: "syntax"})
}

func (p *parser) links(key, text string, line int) {
	for _, m := range link.FindAllStringSubmatch(text, -1) {
		target, _, _ := strings.Cut(m[1], "#")
		if target == "" || remote.MatchString(target) || strings.HasPrefix(target, "/") {
			continue
		}
		target = path.Join(p.dir, strings.ReplaceAll(target, "%20", " "))
		if id := key + "\x00" + target; !strings.HasPrefix(target, "..") && !p.seen[id] {
			p.seen[id] = true
			p.edge(key, Mentions, p.fileKey(target), line)
		}
	}
	for _, m := range codeName.FindAllStringSubmatch(text, -1) {
		if id := key + "\x00`" + m[1]; !p.seen[id] {
			p.seen[id] = true
			p.mentions = append(p.mentions, Mention{key, m[1], line})
		}
	}
}
