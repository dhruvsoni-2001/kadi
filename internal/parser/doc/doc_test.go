package doc

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func fileKey(name string) string { return "r:" + name }

func TestParse(t *testing.T) {
	source := strings.Join([]string{
		"intro", // 1
		"# One *bold*",
		"See [two](../two.md#part), [web](https://example.com) and `Store.Open()`.",
		"```sh",
		"# not a heading",
		"```", // 6
		"## Same",
		"a",
		"## Same ##",
		"",       // 10
		"### In", // 11
		"# Last",
	}, "\r\n")
	g, mentions := Parse("r", "docs/a.md", source, fileKey)
	var got []string
	for _, n := range g.Nodes {
		got = append(got, fmt.Sprintf("%s %d-%d", n.Key, n.StartLine, n.EndLine))
	}
	for _, e := range g.Edges {
		got = append(got, fmt.Sprintf("%s %s %s", e.Source, e.Relation, e.Target))
	}
	want := []string{
		"r:docs/a.md 1-12",
		"r:docs/a.md#Introduction 1-1",
		"r:docs/a.md#One bold 2-6",
		"r:docs/a.md#One bold/Same 7-8",
		"r:docs/a.md#One bold/Same~2 9-9",
		"r:docs/a.md#One bold/Same~2/In 11-11",
		"r:docs/a.md#Last 12-12",
		"r:docs/a.md DEFINES r:docs/a.md#Introduction",
		"r:docs/a.md DEFINES r:docs/a.md#One bold",
		"r:docs/a.md#One bold MENTIONS r:two.md",
		"r:docs/a.md#One bold DEFINES r:docs/a.md#One bold/Same",
		"r:docs/a.md#One bold DEFINES r:docs/a.md#One bold/Same~2",
		"r:docs/a.md#One bold/Same~2 DEFINES r:docs/a.md#One bold/Same~2/In",
		"r:docs/a.md DEFINES r:docs/a.md#Last",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if want := []Mention{{"r:docs/a.md#One bold", "Store.Open", 3}}; !reflect.DeepEqual(mentions, want) {
		t.Errorf("mentions = %v, want %v", mentions, want)
	}
}

func TestLongSectionsAreSplit(t *testing.T) {
	row := "| " + strings.Repeat("x", 500) + " |\n"
	g, _ := Parse("r", "a.md", "# Table\n"+strings.Repeat(row, 7), fileKey)
	if len(g.Nodes) != 5 {
		t.Fatalf("%d nodes, want the file and 4 parts", len(g.Nodes))
	}
	next := 1
	for _, n := range g.Nodes[1:] {
		if n.StartLine != next || len(n.Doc) > partSize {
			t.Errorf("%s: lines %d-%d, %d bytes", n.Key, n.StartLine, n.EndLine, len(n.Doc))
		}
		next = n.EndLine + 1
	}
	if next != 9 {
		t.Errorf("the parts end before line %d, want 9", next)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("a\n# b\n```\n# c\n~~~\n## d\n[x](y.md) `z`")
	f.Add("# a\n# a\n# a~2\n### \n#Introduction\ntext")
	f.Fuzz(func(t *testing.T, source string) {
		g, mentions := Parse("r", "a.md", source, fileKey)
		keys := map[string]bool{}
		for _, n := range g.Nodes {
			if keys[n.Key] {
				t.Fatalf("two nodes have the key %q", n.Key)
			}
			keys[n.Key] = true
		}
		for _, e := range g.Edges {
			if !keys[e.Source] {
				t.Fatalf("an edge starts at %q, which is not a node", e.Source)
			}
		}
		for _, m := range mentions {
			if !keys[m.Source] {
				t.Fatalf("a mention is in %q, which is not a node", m.Source)
			}
		}
	})
}
