package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

func key(name string) string { return "r:" + name }

// links lists the edges of a graph as "RELATION target line", with "?" for a guess.
func links(g store.FileGraph) []string {
	var list []string
	for i, e := range g.Edges {
		if e.Seq != i+1 || e.Source != g.Nodes[0].Key {
			panic(fmt.Sprintf("edge %d: seq %d, source %s", i, e.Seq, e.Source))
		}
		guess := ""
		if e.Certainty == store.Possible {
			guess = "?"
		}
		list = append(list, fmt.Sprintf("%s %s %d%s", e.Relation, strings.TrimPrefix(e.Target, "r:"), e.Line, guess))
	}
	return list
}

func same(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestLanguage(t *testing.T) {
	for name, want := range map[string]string{"a.html": "html", "B.HTM": "html", "s.css": "css", "i.svg": "svg", "a.js": "", "a.md": ""} {
		if got := Language(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestPage(t *testing.T) {
	page := `<!DOCTYPE html>
<html>
<head>
  <link rel="stylesheet" href="css/site.css">
  <link rel="icon" href="/favicon.ico">
  <link rel="canonical" href="https://example.com/">
  <script src="js/app.js?v=3"></script>
  <!-- <script src="old.js"></script> -->
  <style>
    body { background: url('img/back.png'); }
  </style>
</head>
<body>
  <a href="about.html#team">About</a> <a href="#top">Top</a> <a href="mailto:x@example.com">Mail</a>
  <a href="docs/">Docs</a> <a href="../../outside.html">Out</a> <a href="{{ link }}">Made</a>
  <img src="img/logo%20big.png" srcset="img/logo-2x.png 2x, img/logo-3x.png 3x" alt="">
  <a href='about.html'>Again</a>
</body>
</html>
`
	g := Parse("r", "site/index.html", page, key)
	if n := g.Nodes[0]; n.Kind != "file" || n.EndLine != 19 || g.File.Language != "html" {
		t.Errorf("node %+v, language %s", n, g.File.Language)
	}
	same(t, links(g), []string{
		"IMPORTS site/css/site.css 4",
		"IMPORTS favicon.ico 5?",
		"IMPORTS site/js/app.js 7",
		"LINKS site/about.html 14",
		"LINKS site/docs/index.html 15?",
		"IMPORTS site/img/logo big.png 16",
		"IMPORTS site/img/logo-2x.png 16",
		"IMPORTS site/img/logo-3x.png 16",
		"IMPORTS site/img/back.png 10",
	})
}

func TestStyleSheet(t *testing.T) {
	sheet := `@import "base.css";
@import url("../fonts.css") screen;
/* url(old.png) */
.logo { background: url(img/logo.svg) no-repeat; }
@font-face { src: url("fonts/a.woff2?x") format("woff2"), url(data:font/woff;base64,AAA); }
`
	same(t, links(Parse("r", "css/site.css", sheet, key)), []string{
		"IMPORTS css/base.css 1",
		"IMPORTS fonts.css 2",
		"IMPORTS css/img/logo.svg 4",
		"IMPORTS css/fonts/a.woff2 5",
	})
}

func TestPicture(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">
  <use xlink:href="icons.svg#star"/>
  <image href="photo.jpg"/>
</svg>`
	same(t, links(Parse("r", "art/logo.svg", svg, key)), []string{
		"IMPORTS art/icons.svg 2",
		"IMPORTS art/photo.jpg 3",
	})
}

func TestNothing(t *testing.T) {
	if g := Parse("r", "empty.css", "", key); len(g.Edges) != 0 || g.Nodes[0].EndLine != 0 {
		t.Errorf("%+v", g)
	}
	if g := Parse("r", "a.html", "<p>no links</p>\r\n<p>here</p>\r\n", key); len(g.Edges) != 0 || g.Nodes[0].EndLine != 2 {
		t.Errorf("%+v", g)
	}
}
