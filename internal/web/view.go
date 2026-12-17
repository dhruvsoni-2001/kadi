package web

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Limits that keep a picture readable and a reply small.
const (
	maxBubbles  = 1200
	maxChildren = 150 // shown in one open group; the rest become one bubble
	maxLines    = 5000
	startMin    = 25 // open groups at the start until this many bubbles show
	startMax    = 80
)

// Bubble is one thing in the picture: a group, or a node inside an open file.
type Bubble struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Kind   string `json:"kind"` // "folder", "more" or the kind of a node
	Path   string `json:"path"`
	Parent string `json:"parent"` // the open group it is in
	Key    string `json:"key,omitempty"`
	Entry  string `json:"entry,omitempty"`
	Items  int    `json:"items"` // nodes inside, not counting files
	Uses   int    `json:"uses"`  // links from and to other places
	Group  bool   `json:"group"` // it can be opened
}

// Line joins two bubbles. It stands for every link between what is inside them.
type Line struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Calls    int    `json:"calls,omitempty"`
	Imports  int    `json:"imports,omitempty"`
	Other    int    `json:"other,omitempty"`
	Contains int    `json:"contains,omitempty"`
}

// View is a picture of the graph with some groups open.
type View struct {
	Bubbles []Bubble `json:"bubbles"`
	Lines   []Line   `json:"lines"`
	Open    []string `json:"open"` // after opening what was asked for
	Cut     bool     `json:"cut"`  // the thinnest lines were left out
}

// place is a folder, a file or a node in a tree that follows the folders.
type place struct {
	bubble   Bubble
	parent   int
	children []int
}

// universe is a whole graph, ready to be drawn at any level of detail.
type universe struct {
	places []place // parents come before their children; the first is the root
	byID   map[string]int
	links  []store.Link // between places
}

func newUniverse(graph store.Snapshot) *universe {
	u := &universe{byID: map[string]int{}}
	u.add(-1, Bubble{ID: "folder:", Kind: "folder", Group: true})

	// Folders and files come first, so that a file's nodes can be put inside it.
	var folder func(name string) int
	folder = func(name string) int {
		if name == "." {
			return 0
		}
		if i, ok := u.byID["folder:"+name]; ok {
			return i
		}
		return u.add(folder(path.Dir(name)), Bubble{ID: "folder:" + name, Label: path.Base(name), Kind: "folder", Path: name, Group: true})
	}
	for _, n := range graph.Nodes {
		if _, ok := u.byID["file:"+n.Path]; !ok {
			u.add(folder(path.Dir(n.Path)), Bubble{ID: "file:" + n.Path, Label: path.Base(n.Path), Kind: "file", Path: n.Path})
		}
	}
	at := make([]int, len(graph.Nodes))
	for i, n := range graph.Nodes {
		file := u.byID["file:"+n.Path]
		if n.Kind == "file" {
			u.places[file].bubble.Key, u.places[file].bubble.Entry = n.Key, n.Entry
			at[i] = file
			continue
		}
		label := n.QualifiedName
		if n.Kind == "section" {
			label = n.Name // the full one repeats every heading above it
		}
		at[i] = u.add(file, Bubble{ID: n.Key, Key: n.Key, Label: label, Kind: n.Kind, Path: n.Path, Entry: n.Entry})
		u.places[file].bubble.Group = true
		for p := file; p >= 0; p = u.places[p].parent {
			u.places[p].bubble.Items++
		}
	}
	// Code that runs when a file loads, and its imports, belong to the file. In
	// an open file they need a bubble of their own.
	for i, n := range graph.Nodes {
		if file := at[i]; n.Kind == "file" && u.places[file].bubble.Group {
			b := u.places[file].bubble
			b.ID, b.Kind, b.Items, b.Group = n.Key, "file", 0, false
			at[i] = u.add(file, b)
		}
	}
	for _, l := range graph.Links {
		l.From, l.To = at[l.From], at[l.To]
		if l.From == l.To {
			continue
		}
		u.links = append(u.links, l)
		if l.Relation != defines {
			for _, end := range []int{l.From, l.To} {
				for p := end; p > 0; p = u.places[p].parent {
					u.places[p].bubble.Uses += l.Count
				}
			}
		}
	}
	for i := range u.places {
		slices.SortFunc(u.places[i].children, func(a, b int) int {
			x, y := u.places[a].bubble, u.places[b].bubble
			return cmp.Or(cmp.Compare(y.Uses, x.Uses), cmp.Compare(y.Items, x.Items), cmp.Compare(x.ID, y.ID))
		})
	}
	return u
}

// defines links a file or a class to what is in it.
const defines = store.Relation("DEFINES")

func (u *universe) add(parent int, b Bubble) int {
	i := len(u.places)
	u.places = append(u.places, place{bubble: b, parent: parent})
	u.byID[b.ID] = i
	if parent >= 0 {
		u.places[parent].children = append(u.places[parent].children, i)
	}
	return i
}

// start returns the groups to open first: the largest folders, until there is
// something to look at.
func (u *universe) start() []string {
	open, count := []string{}, len(u.places[0].children)
	closed := slices.Clone(u.places[0].children)
	for count < startMin {
		best := -1
		for i, p := range closed {
			b, size := u.places[p].bubble, len(u.places[p].children)
			if b.Kind == "folder" && count+size-1 <= startMax && (best < 0 || b.Items > u.places[closed[best]].bubble.Items) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		p := closed[best]
		open = append(open, u.places[p].bubble.ID)
		closed = append(slices.Delete(closed, best, best+1), u.places[p].children...)
		count += len(u.places[p].children) - 1
	}
	return open
}

// view draws the graph with the groups in open opened. The nodes in reveal show
// too, with the groups around them opened as far as needed.
func (u *universe) view(open, reveal []string) View {
	opened := map[int]bool{0: true} // false: only for what is revealed in it
	revealed := map[int]bool{}
	for _, key := range reveal {
		p, ok := u.byID[key]
		if !ok {
			continue
		}
		for ; p > 0; p = u.places[p].parent {
			revealed[p] = true
			if parent := u.places[p].parent; parent > 0 && !opened[parent] {
				opened[parent] = false
			}
		}
	}
	for _, id := range open {
		if p, ok := u.byID[id]; ok && u.places[p].bubble.Group {
			opened[p] = true
		}
	}

	v := View{Bubbles: []Bubble{}, Lines: []Line{}, Open: []string{}}
	shown := make([]int, len(u.places)) // which bubble stands for a place, or -1
	for i := range shown {
		shown[i] = -1
	}
	show := func(p int, b Bubble, parent int) {
		shown[p] = len(v.Bubbles)
		b.Parent = u.places[parent].bubble.ID
		v.Bubbles = append(v.Bubbles, b)
	}
	expanded := make([]bool, len(u.places))
	for queue := []int{0}; len(queue) > 0; queue = queue[1:] {
		p := queue[0]
		expanded[p] = true
		room := maxChildren
		if !opened[p] && u.places[p].bubble.Kind == "file" {
			room = 0
		}
		var rest []int
		for _, c := range u.places[p].children {
			_, isOpen := opened[c]
			switch {
			case !revealed[c] && (room == 0 || len(v.Bubbles)+len(queue) >= maxBubbles):
				rest = append(rest, c)
			case isOpen:
				queue = append(queue, c)
				v.Open = append(v.Open, u.places[c].bubble.ID)
				room = max(0, room-1)
			default:
				show(c, u.places[c].bubble, p)
				room = max(0, room-1)
			}
		}
		if len(rest) == 0 {
			continue
		}
		parent := u.places[p].bubble
		more := Bubble{ID: "more:" + parent.ID, Label: fmt.Sprintf("%d more", len(rest)), Kind: "more", Path: parent.Path}
		for _, c := range rest {
			b := u.places[c].bubble
			more.Items, more.Uses = more.Items+max(1, b.Items), more.Uses+b.Uses
		}
		show(rest[0], more, p)
		for _, c := range rest[1:] {
			shown[c] = shown[rest[0]]
		}
	}
	// What is inside a closed group is drawn as that group.
	for i, p := range u.places {
		if shown[i] < 0 && !expanded[i] {
			shown[i] = shown[p.parent]
		}
	}

	lines := map[[2]int]*Line{}
	for _, l := range u.links {
		from, to := shown[l.From], shown[l.To]
		if from < 0 || to < 0 || from == to {
			continue
		}
		line := lines[[2]int{from, to}]
		if line == nil {
			line = &Line{From: v.Bubbles[from].ID, To: v.Bubbles[to].ID}
			lines[[2]int{from, to}] = line
		}
		switch l.Relation {
		case store.Calls:
			line.Calls += l.Count
		case store.Imports:
			line.Imports += l.Count
		case defines:
			line.Contains += l.Count
		default:
			line.Other += l.Count
		}
	}
	for _, line := range lines {
		v.Lines = append(v.Lines, *line)
	}
	weight := func(l Line) int { return l.Calls + l.Imports + l.Other }
	slices.SortFunc(v.Lines, func(a, b Line) int {
		return cmp.Or(cmp.Compare(weight(b), weight(a)), strings.Compare(a.From, b.From), strings.Compare(a.To, b.To))
	})
	if len(v.Lines) > maxLines {
		v.Lines, v.Cut = v.Lines[:maxLines], true
	}
	return v
}
