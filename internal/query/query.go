// Package query answers questions about a graph as text, for people and agents.
// An answer never goes over its token limit: it gives less detail instead.
package query

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/embed"
	"github.com/dhruvsoni-2001/kadi/internal/parser/doc"
	"github.com/dhruvsoni-2001/kadi/internal/security/redact"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const (
	flowDepth   = 6
	flowSteps   = 5000
	impactDepth = 4
	maxNodes    = 200
	maxCounts   = 10
	// maxDoc keeps one long description from filling a list of results.
	maxDoc = 160
)

// Engine answers questions about one folder.
type Engine struct {
	Store  *store.Store
	Folder string       // where the source files are
	Model  *embed.Model // nil means searching by words only
}

// Answer is a finished answer.
type Answer struct {
	Text  string
	Nodes int // how many nodes it shows
}

// Tokens estimates how many tokens a model needs for s. The exact number
// depends on the model. Text and code take about four bytes a token, so
// counting three makes it unlikely that the real number is higher.
func Tokens(s string) int { return (len(s) + 2) / 3 }

// Search finds nodes by words and, with a model, by meaning.
func (e *Engine) Search(ctx context.Context, text string, kinds []string, limit, maxTokens int) (Answer, error) {
	results, err := e.Matches(ctx, text, kinds, limit)
	if err != nil {
		return Answer{}, err
	}
	if len(results) == 0 {
		return Answer{}, fmt.Errorf("nothing matches %q", text)
	}
	return fit(maxTokens, 3, func(p *page, detail int) {
		for _, r := range results {
			n := r.Node
			lines := []string{fmt.Sprintf("%s  %s  %s", n.Kind, n.QualifiedName, place(n))}
			if detail >= 2 && n.Signature != "" && n.Signature != n.QualifiedName {
				lines = append(lines, "  "+n.Signature)
			}
			if d := summary(n); detail >= 1 && d != "" {
				lines = append(lines, "  "+d)
			}
			if !p.add(lines...) {
				return
			}
			p.nodes++
		}
	}), nil
}

// Matches is Search without the text.
func (e *Engine) Matches(ctx context.Context, text string, kinds []string, limit int) ([]store.Result, error) {
	q := store.Query{Text: text, Kinds: kinds, Limit: limit}
	if e.Model != nil {
		q.Vector, q.Model = e.Model.Encode(text), e.Model.Name()
	}
	return e.Store.Search(ctx, q)
}

// summary returns the start of a description on one line.
func summary(n store.Node) string {
	text := n.Doc
	if n.Kind == "section" { // its first line is the heading
		_, text, _ = strings.Cut(text, "\n")
	}
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > maxDoc {
		text = string(r[:maxDoc]) + "…"
	}
	return text
}

func place(n store.Node) string {
	if n.StartLine == 0 || n.Kind == "file" {
		return n.Path
	}
	return fmt.Sprintf("%s:%d", n.Path, n.StartLine)
}

// Entries lists where the code can start. Tests are only counted, unless all is
// set.
func (e *Engine) Entries(ctx context.Context, all bool, maxTokens int) (Answer, error) {
	nodes, err := e.Store.EntryPoints(ctx, "")
	if err != nil {
		return Answer{}, err
	}
	return fit(maxTokens, 1, func(p *page, _ int) { writeEntries(p, nodes, all) }), nil
}

func writeEntries(p *page, nodes []store.Node, all bool) {
	tests := 0
	for _, n := range nodes {
		if n.Entry == "test" && !all {
			tests++
			continue
		}
		if p.add(fmt.Sprintf("%s  %s  %s", n.Entry, n.QualifiedName, place(n))) {
			p.nodes++
		}
	}
	if tests > 0 {
		p.add(fmt.Sprintf("%d tests are hidden.", tests))
	}
}

// Overview describes the whole folder.
func (e *Engine) Overview(ctx context.Context, maxTokens int) (Answer, error) {
	stats, err := e.Store.Stats(ctx, 10)
	if err != nil {
		return Answer{}, err
	}
	entries, err := e.Store.EntryPoints(ctx, "")
	if err != nil {
		return Answer{}, err
	}
	return fit(maxTokens, 1, func(p *page, _ int) {
		list := func(title string, counts []store.Count) {
			var parts []string
			other := 0
			for i, c := range counts {
				if i >= maxCounts || c.Name == "" {
					other += c.Count
					continue
				}
				parts = append(parts, fmt.Sprintf("%s %d", c.Name, c.Count))
			}
			if other > 0 {
				parts = append(parts, fmt.Sprintf("other %d", other))
			}
			p.add(title + ": " + strings.Join(parts, ", "))
		}
		p.add("Folder: " + filepath.Base(e.Folder))
		list("Files", stats.Files)
		list("Contents", stats.Nodes)
		if len(stats.MostUsed) > 0 {
			p.add("", "Called from the most places:")
			for _, u := range stats.MostUsed {
				if p.add(fmt.Sprintf("  %s  %s  (%d callers)", u.Node.QualifiedName, place(u.Node), u.Callers)) {
					p.nodes++
				}
			}
		}
		if len(entries) > 0 {
			p.add("", "Where the code can start:")
			writeEntries(p, entries, false)
		}
	}), nil
}

// Flow lists what a function runs, in order. Calls to code outside the folder
// are only counted, unless all is set.
func (e *Engine) Flow(ctx context.Context, name string, depth int, all bool, maxTokens int) (Answer, error) {
	start, err := e.find(ctx, name, "function", "method", "macro", "route", "file")
	if err != nil {
		return Answer{}, err
	}
	if depth <= 0 || depth > 10 {
		depth = flowDepth
	}
	// Outer calls matter most, so a long answer loses its deepest levels first.
	var flows [][]store.Step
	var cut []bool
	for d := range depth {
		steps, truncated, err := e.Store.Flow(ctx, start.Key, d+1, flowSteps)
		if err != nil {
			return Answer{}, err
		}
		flows, cut = append(flows, steps), append(cut, truncated)
		if !truncated {
			break
		}
	}
	return fit(maxTokens, len(flows), func(p *page, detail int) {
		p.add(fmt.Sprintf("%s  %s", start.QualifiedName, place(start)))
		p.nodes++
		hidden := writeSteps(p, flows[detail], all)
		if hidden > 0 {
			p.add(fmt.Sprintf("%d calls to libraries or unknown code are hidden.", hidden))
		}
		if cut[detail] {
			p.add(fmt.Sprintf("Calls more than %d levels deep are left out. Start from one of the functions above to see them.", detail+1))
		}
	}), nil
}

func writeSteps(p *page, steps []store.Step, all bool) (hidden int) {
	numbers := make([]int, 12) // steps are numbered at each level, as in 2.1.3
	for _, step := range steps {
		if step.Node == nil && !all {
			hidden++
			continue
		}
		numbers[step.Depth]++
		clear(numbers[step.Depth+1:])
		label := strings.Trim(strings.ReplaceAll(fmt.Sprint(numbers[1:step.Depth+1]), " ", "."), "[]")
		what, where := step.Call.Target, "outside this folder"
		if step.Node != nil {
			what, where = step.Node.QualifiedName, place(*step.Node)
		}
		if !p.add(fmt.Sprintf("%s%s  %s  %s%s", strings.Repeat("  ", step.Depth), label, what, where, notes(step))) {
			return hidden
		}
		p.nodes++
	}
	return hidden
}

func notes(step store.Step) string {
	var list []string
	switch step.Call.Timing {
	case store.Deferred:
		list = append(list, "at the end")
	case store.Concurrent:
		list = append(list, "at the same time")
	case store.Callback:
		list = append(list, "only if called back")
	}
	if step.Call.InLoop {
		list = append(list, "repeats")
	}
	if step.Call.Condition != "" {
		list = append(list, "if: "+step.Call.Condition)
	}
	if step.Call.Certainty == store.Possible && step.Call.Timing != store.Callback {
		list = append(list, "a guess")
	}
	if step.Repeated {
		list = append(list, "shown above")
	}
	if len(list) == 0 {
		return ""
	}
	return "  (" + strings.Join(list, "; ") + ")"
}

// Impact lists what could break if a function or type changes, nearest first.
func (e *Engine) Impact(ctx context.Context, name string, maxTokens int) (Answer, error) {
	n, err := e.find(ctx, name, "function", "method", "macro", "route", "class", "struct", "union", "interface", "type", "enum", "record", "annotation",
		"table", "view", "database", "file")
	if err != nil {
		return Answer{}, err
	}
	relations := []store.Relation{store.Calls, "EXTENDS", "REFERENCES", "STORED_IN"}
	if n.Kind == "file" {
		relations = []store.Relation{store.Imports}
	}
	found, truncated, err := e.Store.Reach(ctx, n.Key, store.In, impactDepth, maxNodes, relations...)
	if err != nil {
		return Answer{}, err
	}
	if len(found) == 0 {
		return Answer{Text: fmt.Sprintf("Nothing in this folder uses %s, as far as kadi can see.", n.QualifiedName)}, nil
	}
	return fit(maxTokens, 1, func(p *page, _ int) {
		p.add(fmt.Sprintf("Changing %s  %s  can affect these. The number is how many steps away each one is.", n.QualifiedName, place(n)))
		for _, r := range found {
			if p.add(fmt.Sprintf("  %d  %s  %s", r.Distance, r.Node.QualifiedName, place(r.Node))) {
				p.nodes++
			}
		}
		if truncated {
			p.add(fmt.Sprintf("Only the first %d are listed.", maxNodes))
		}
	}), nil
}

// Order lists which files load before a file.
func (e *Engine) Order(ctx context.Context, name string, maxTokens int) (Answer, error) {
	n, err := e.find(ctx, filepath.ToSlash(name), "file")
	if err != nil {
		return Answer{}, err
	}
	loaded, err := e.Store.LoadOrder(ctx, n.Key, flowSteps)
	if err != nil {
		return Answer{}, err
	}
	return fit(maxTokens, 1, func(p *page, _ int) {
		for i, l := range loaded {
			note := ""
			if l.Cycle {
				note = "  (part of a circle of imports)"
			}
			if p.add(fmt.Sprintf("%3d  %s%s", i+1, l.Node.Path, note)) {
				p.nodes++
			}
		}
	}), nil
}

// Read shows one thing with what it calls, what calls it, and its text. Long
// text is cut; fromLine continues it.
func (e *Engine) Read(ctx context.Context, name string, fromLine, maxTokens int) (Answer, error) {
	n, err := e.find(ctx, name)
	if err != nil {
		return Answer{}, err
	}
	related := map[string][]store.Reached{}
	titles := []string{"Calls", "Called by", "Contains", "Mentions", "Mentioned in", "Stored in", "Holds", "References", "Referenced by"}
	for i, q := range []struct {
		direction store.Direction
		relation  store.Relation
	}{{store.Out, store.Calls}, {store.In, store.Calls}, {store.Out, doc.Defines}, {store.Out, doc.Mentions}, {store.In, doc.Mentions},
		{store.Out, "STORED_IN"}, {store.In, "STORED_IN"}, {store.Out, "REFERENCES"}, {store.In, "REFERENCES"}} {
		if fromLine > 0 {
			break // the caller has seen these
		}
		depth := 1
		if n.Kind == "file" && q.relation == doc.Defines {
			depth = 3 // a document often has one main heading, and a class has methods
		}
		related[titles[i]], _, err = e.Store.Reach(ctx, n.Key, q.direction, depth, maxNodes, q.relation)
		if err != nil {
			return Answer{}, err
		}
	}
	slices.SortStableFunc(related["Contains"], func(a, b store.Reached) int { return cmp.Compare(a.Node.StartLine, b.Node.StartLine) })
	lines, err := e.source(n)
	if err != nil {
		lines = nil
	}
	return fit(maxTokens, 1, func(p *page, _ int) {
		p.add(fmt.Sprintf("%s  %s  %s", n.Kind, n.QualifiedName, place(n)))
		p.nodes++
		if n.Doc != "" && n.Kind != "section" && fromLine == 0 {
			p.add(n.Doc)
		}
		for _, title := range titles {
			p.list(title, related[title], n.Path)
		}
		if lines == nil {
			p.add("", n.Signature, "The file can't be read now, so its text is not shown.")
			return
		}
		first := max(1, n.StartLine)
		last := min(max(n.EndLine, first), len(lines))
		if n.EndLine == 0 {
			last = len(lines)
		}
		// A file's outline says more than its first lines.
		if n.Kind == "file" && fromLine == 0 && len(related["Contains"]) > 0 {
			p.add("", fmt.Sprintf("It has %d lines. To read them, use from_line.", last))
			return
		}
		p.add("")
		for i := max(first, fromLine); i <= last; i++ {
			if !p.add(fmt.Sprintf("%d\t%s", i, lines[i-1])) {
				p.more = fmt.Sprintf("Cut at the token limit. To continue, use from_line %d (the end is %d).", i, last)
				return
			}
		}
	}), nil
}

// Source returns the lines of a node, as they are in its file now, with secrets
// removed.
func (e *Engine) Source(n store.Node) ([]string, error) {
	lines, err := e.source(n)
	if err != nil {
		return nil, err
	}
	first, last := max(1, n.StartLine), min(n.EndLine, len(lines))
	if n.EndLine == 0 {
		last = len(lines)
	}
	if first > last {
		return nil, fmt.Errorf("%s has changed since it was indexed", n.Path)
	}
	lines = lines[first-1 : last]
	for i := range lines {
		lines[i] = visible(lines[i])
	}
	return lines, nil
}

// source returns the lines of a node's file, with secrets removed.
func (e *Engine) source(n store.Node) ([]string, error) {
	folder, err := os.OpenRoot(e.Folder) // paths can't lead outside it
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	info, err := folder.Lstat(n.Path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("%s is not a normal file", n.Path)
	}
	data, err := folder.ReadFile(n.Path)
	if err != nil {
		return nil, err
	}
	text, _ := redact.Text(n.Path, string(data), redact.Options{})
	return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), nil
}

// find returns the only node that name refers to. It can be a name such as Open,
// a longer one such as Store.Open, or a full key. No kinds means any.
func (e *Engine) find(ctx context.Context, name string, kinds ...string) (store.Node, error) {
	if n, err := e.Store.Node(ctx, name); err == nil {
		return n, nil
	}
	// The last part is the file's name in src/main.go, but the method's in Store.Open.
	var nodes []store.Node
	for _, separator := range []string{"/", "."} {
		named, err := e.Store.Named(ctx, name[strings.LastIndex(name, separator)+1:])
		if err != nil {
			return store.Node{}, err
		}
		for _, n := range named {
			if (len(kinds) == 0 || slices.Contains(kinds, n.Kind)) && !slices.Contains(nodes, n) &&
				(n.Name == name || n.QualifiedName == name || strings.HasSuffix(n.QualifiedName, "/"+name)) {
				nodes = append(nodes, n)
			}
		}
	}
	// A complete name beats the end of a longer one.
	whole := slices.DeleteFunc(slices.Clone(nodes), func(n store.Node) bool { return n.QualifiedName != name })
	if len(whole) == 1 {
		nodes = whole
	}
	switch len(nodes) {
	case 0:
		return store.Node{}, fmt.Errorf("nothing is named %q; search for it first", name)
	case 1:
		return nodes[0], nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d things are named %q. Use one of these:", len(nodes), name)
	for _, n := range nodes[:min(len(nodes), 20)] {
		b.WriteString("\n  " + n.Key)
	}
	if len(nodes) > 20 {
		b.WriteString("\n  ...")
	}
	return store.Node{}, fmt.Errorf("%s", b.String())
}
