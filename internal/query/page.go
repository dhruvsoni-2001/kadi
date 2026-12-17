package query

import (
	"fmt"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// reserve is kept free for the note that says text was left out.
const reserve = 120

// page collects lines up to a size.
type page struct {
	text  strings.Builder
	limit int // in bytes; 0 means none
	nodes int
	full  bool
	more  string // what to say if it is full
}

// add writes lines together, or none of them if they don't fit. After that, the
// page takes nothing more, so that no gap goes unnoticed.
func (p *page) add(lines ...string) bool {
	text := visible(strings.Join(lines, "\n")) + "\n"
	if p.full || p.limit > 0 && p.text.Len()+len(text) > p.limit-reserve {
		p.full = true
		return false
	}
	p.text.WriteString(text)
	return true
}

// list writes related nodes on one line each, using at most a quarter of the
// page. Nodes in the same file are shown without it.
func (p *page) list(title string, nodes []store.Reached, file string) {
	if len(nodes) == 0 || !p.add(title+":") {
		return
	}
	size := 0
	for i, r := range nodes {
		where := place(r.Node)
		if r.Node.Path == file {
			where = fmt.Sprintf("line %d", r.Node.StartLine)
		}
		line := "  " + r.Node.QualifiedName + "  " + where
		if size += len(line); p.limit > 0 && size > p.limit/4 {
			p.add(fmt.Sprintf("  and %d more", len(nodes)-i))
			return
		}
		if p.add(line) {
			p.nodes++
		}
	}
}

// fit calls write with less and less detail until the result is within
// maxTokens, or cuts the least detailed one. 0 means no limit.
func fit(maxTokens, details int, write func(p *page, detail int)) Answer {
	for detail := details - 1; ; detail-- {
		p := &page{limit: maxTokens * 3}
		write(p, detail)
		if p.full && detail > 0 {
			continue
		}
		if p.full {
			if p.more == "" {
				p.more = "Cut at the token limit. Ask for something narrower, or allow more tokens."
			}
			p.text.WriteString(p.more + "\n")
		}
		return Answer{Text: p.text.String(), Nodes: p.nodes}
	}
}

// visible removes characters that a person can't see but a model can read. They
// can hide instructions in a file or make text look different from what it is.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 0xE0000 && r <= 0xE007F, // tags
			r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, // changes of direction
			r >= 0x2060 && r <= 0x2064, r == 0x200B, r == 0xFEFF, // invisible spaces
			r < ' ' && r != '\n' && r != '\t', r == 0x7F:
			return -1
		}
		return r
	}, s)
}
