// Package redact removes secrets and personal data from text before it is
// stored, embedded or sent to a model.
//
// It finds known token formats, values assigned to names such as "password",
// and common kinds of personal data. It can't recognize a secret that has no
// known format and no telling name.
package redact

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Options changes what is removed. Secrets are always removed.
type Options struct {
	KeepPersonalData bool
}

// Finding describes something that was removed. It never holds the value.
type Finding struct {
	Rule string
	Line int // starting at 1
}

type span struct {
	start, end int
	rule       int // position in rules; a lower one gives the more exact name
}

const placeholderStart = "[REDACTED:"

// Text returns text with every secret replaced by a placeholder such as
// [REDACTED:github-token:1]. The same value gets the same number within one
// call, so uses of one secret can still be linked. Line numbers do not change.
//
// The path decides whether unquoted values are checked, as in password=abc.
func Text(path, text string, o Options) (string, []Finding) {
	src := newSource(path, text)
	var spans []span
	for i, r := range rules {
		if r.personal && o.KeepPersonalData {
			continue
		}
		for _, s := range r.find(src) {
			// Text that was already redacted stays as it is.
			if s[1] > s[0] && !strings.HasPrefix(text[s[0]:], placeholderStart) {
				spans = append(spans, span{s[0], s[1], i})
			}
		}
	}
	if len(spans) == 0 {
		return text, nil
	}
	spans = merge(spans)

	var out strings.Builder
	var findings []Finding
	numbers := map[string]int{} // by rule and value
	used := map[int]int{}       // by rule
	position, line := 0, 1
	for _, s := range spans {
		before, value := text[position:s.start], text[s.start:s.end]
		line += strings.Count(before, "\n")
		name := rules[s.rule].name
		id := name + "\x00" + value
		if numbers[id] == 0 {
			used[s.rule]++
			numbers[id] = used[s.rule]
		}
		out.WriteString(before)
		fmt.Fprintf(&out, "%s%s:%d]", placeholderStart, name, numbers[id])
		lines := strings.Count(value, "\n")
		out.WriteString(strings.Repeat("\n", lines))
		findings = append(findings, Finding{Rule: name, Line: line})
		line += lines
		position = s.end
	}
	out.WriteString(text[position:])
	return out.String(), findings
}

// merge joins overlapping spans, so that no part of either is left in the text.
func merge(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.rule, b.rule))
	})
	merged := spans[:1]
	for _, s := range spans[1:] {
		last := &merged[len(merged)-1]
		if s.start >= last.end {
			merged = append(merged, s)
			continue
		}
		last.end = max(last.end, s.end)
		last.rule = min(last.rule, s.rule)
	}
	return merged
}
