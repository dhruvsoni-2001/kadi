package buildcheck

import (
	"testing"
	"unsafe"

	ts "github.com/tree-sitter/go-tree-sitter"
	golang "github.com/tree-sitter/tree-sitter-go/bindings/go"
	javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

func TestGrammarsFindSymbols(t *testing.T) {
	tests := []struct {
		name     string
		language unsafe.Pointer
		source   string
		query    string
		want     string
	}{
		{"go", golang.Language(), "package a\nfunc hello() {}", `(function_declaration name: (identifier) @n)`, "hello"},
		{"javascript", javascript.Language(), "function hello() {}", `(function_declaration name: (identifier) @n)`, "hello"},
		{"typescript", typescript.LanguageTypescript(), "interface Hello { a: string }", `(interface_declaration name: (type_identifier) @n)`, "Hello"},
		{"tsx", typescript.LanguageTSX(), "const a = <Hello />", `(jsx_self_closing_element name: (identifier) @n)`, "Hello"},
		{"python", python.Language(), "def hello():\n    pass\n", `(function_definition name: (identifier) @n)`, "hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			language := ts.NewLanguage(tt.language)
			parser := ts.NewParser()
			defer parser.Close()
			if err := parser.SetLanguage(language); err != nil {
				t.Fatal(err)
			}
			source := []byte(tt.source)
			tree := parser.Parse(source, nil)
			defer tree.Close()
			if tree.RootNode().HasError() {
				t.Fatalf("parse error: %s", tree.RootNode().ToSexp())
			}
			query, queryErr := ts.NewQuery(language, tt.query)
			if queryErr != nil {
				t.Fatal(queryErr)
			}
			defer query.Close()
			cursor := ts.NewQueryCursor()
			defer cursor.Close()
			matches := cursor.Matches(query, tree.RootNode(), source)
			match := matches.Next()
			if match == nil {
				t.Fatalf("no match in %s", tree.RootNode().ToSexp())
			}
			if got := match.Captures[0].Node.Utf8Text(source); got != tt.want {
				t.Errorf("found %q, want %q", got, tt.want)
			}
		})
	}
}
