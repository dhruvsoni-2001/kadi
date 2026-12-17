package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const (
	nodeColumns = `n.key, n.kind, n.name, n.qualified_name, n.signature, n.doc, n.start_line, n.end_line, n.entry, f.repo, f.path`
	selectNode  = `SELECT ` + nodeColumns + ` FROM nodes n JOIN files f ON f.id = n.file_id WHERE n.key = ?`
	kindFilter  = `AND rowid IN (SELECT id FROM nodes WHERE kind IN (SELECT value FROM json_each(?)))`

	defaultLimit = 20
	maxLimit     = 200
	// rrfK is the usual constant for reciprocal rank fusion. It keeps the top
	// result of one list from outweighing agreement between both.
	rrfK = 60
)

// Query describes a search. Text, Vector or both must be set.
type Query struct {
	Text   string
	Vector []float32
	Model  string   // that made Vector; stored vectors of another model are ignored
	Kinds  []string // empty means every kind
	Limit  int      // 0 means 20; at most 200
}

// Result is a node found by Search. A higher score is a better match.
type Result struct {
	Node  Node
	Score float64
}

type scanner interface{ Scan(...any) error }

func scanNode(row scanner, extra ...any) (Node, error) {
	var n Node
	err := row.Scan(append([]any{&n.Key, &n.Kind, &n.Name, &n.QualifiedName, &n.Signature, &n.Doc,
		&n.StartLine, &n.EndLine, &n.Entry, &n.Repo, &n.Path}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return n, err
}

// Node returns the node with the given key.
func (s *Store) Node(ctx context.Context, key string) (Node, error) {
	n, err := scanNode(s.reader.QueryRowContext(ctx, selectNode, key))
	if err != nil {
		return Node{}, fmt.Errorf("node %q: %w", key, err)
	}
	return n, nil
}

// Named returns the nodes with exactly this name.
func (s *Store) Named(ctx context.Context, name string) ([]Node, error) {
	nodes, err := s.nodes(ctx, `SELECT `+nodeColumns+` FROM nodes n JOIN files f ON f.id = n.file_id
		WHERE n.name = ? ORDER BY n.key`, name)
	if err != nil {
		return nil, fmt.Errorf("nodes named %q: %w", name, err)
	}
	return nodes, nil
}

// EntryPoints returns the nodes where execution can start, in one repository or,
// if repo is empty, in all of them.
func (s *Store) EntryPoints(ctx context.Context, repo string) ([]Node, error) {
	nodes, err := s.nodes(ctx, `SELECT `+nodeColumns+` FROM nodes n JOIN files f ON f.id = n.file_id
		WHERE n.entry <> '' AND ?1 IN ('', f.repo) ORDER BY n.entry, n.key`, repo)
	if err != nil {
		return nil, fmt.Errorf("entry points: %w", err)
	}
	return nodes, nil
}

// WithoutVectors returns the nodes that have no vector yet, except those of one
// kind. Call UseModel first.
func (s *Store) WithoutVectors(ctx context.Context, exceptKind string) ([]Node, error) {
	nodes, err := s.nodes(ctx, `SELECT `+nodeColumns+` FROM nodes n JOIN files f ON f.id = n.file_id
		WHERE n.kind <> ? AND n.id NOT IN (SELECT rowid FROM node_vectors) ORDER BY n.key`, exceptKind)
	if err != nil {
		return nil, fmt.Errorf("nodes without vectors: %w", err)
	}
	return nodes, nil
}

func (s *Store) nodes(ctx context.Context, query string, args ...any) ([]Node, error) {
	rows, err := s.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// Search finds nodes by keyword, by meaning, or by both with the rankings
// combined.
func (s *Store) Search(ctx context.Context, q Query) ([]Result, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	kinds, err := json.Marshal(q.Kinds)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	// Look deeper than the limit, so that a node ranked low in both lists can
	// still beat one that appears in a single list.
	depth := limit * 3

	var lists [][]Node
	if match := matchExpression(q.Text); match != "" {
		filter, args := "", []any{match}
		if len(q.Kinds) > 0 {
			// The plus keeps SQLite from matching the text again for every node.
			filter = strings.Replace(kindFilter, "rowid", "+rowid", 1)
			args = append(args, string(kinds))
		}
		// Pick the best rows before reading the rest of their data.
		nodes, err := s.nodes(ctx, `WITH hits AS MATERIALIZED (
				SELECT rowid AS id, bm25(node_search, 10, 5, 8, 2, 1) AS score
				FROM node_search WHERE node_search MATCH ? `+filter+` ORDER BY score, rowid LIMIT ?)
			SELECT `+nodeColumns+` FROM hits JOIN nodes n ON n.id = hits.id JOIN files f ON f.id = n.file_id
			ORDER BY hits.score, n.key`, append(args, depth)...)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}
		lists = append(lists, nodes)
	}
	if len(q.Vector) > 0 {
		nodes, err := s.searchVectors(ctx, q, string(kinds), depth)
		if err != nil {
			return nil, fmt.Errorf("search: %w", err)
		}
		lists = append(lists, nodes)
	}

	found := map[string]*Result{}
	for _, nodes := range lists {
		for rank, n := range nodes {
			if found[n.Key] == nil {
				found[n.Key] = &Result{Node: n}
			}
			found[n.Key].Score += 1 / float64(rrfK+rank+1)
		}
	}
	results := make([]Result, 0, len(found))
	for _, r := range found {
		results = append(results, *r)
	}
	slices.SortFunc(results, func(a, b Result) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Node.Key, b.Node.Key))
	})
	return results[:min(limit, len(results))], nil
}

func (s *Store) searchVectors(ctx context.Context, q Query, kinds string, depth int) ([]Node, error) {
	var model string
	var size int
	err := s.reader.QueryRowContext(ctx, `SELECT name, size FROM vector_model`).Scan(&model, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // no vectors stored yet
	}
	if err != nil {
		return nil, err
	}
	if q.Model != "" && q.Model != model {
		return nil, nil
	}
	if len(q.Vector) != size {
		return nil, fmt.Errorf("vector has size %d, want %d", len(q.Vector), size)
	}
	filter, args := "", []any{encodeVector(q.Vector), depth}
	if len(q.Kinds) > 0 {
		filter = kindFilter
		args = append(args, kinds)
	}
	return s.nodes(ctx, `WITH hits AS MATERIALIZED (
			SELECT rowid AS id, distance FROM node_vectors WHERE embedding MATCH vec_int8(?) AND k = ? `+filter+`)
		SELECT `+nodeColumns+` FROM hits JOIN nodes n ON n.id = hits.id JOIN files f ON f.id = n.file_id
		ORDER BY hits.distance, n.key`, args...)
}

// fillers say nothing about what a question is looking for. Words that also
// carry meaning in code, such as if, for, not and from, are left out.
var fillers = strings.Fields(`a about an and are as at be by can do does how i in is it its me my of on or our
	so that the their them there these they this to was we were what when where which who why will with you your`)

// matchExpression turns free text into a safe FTS5 query that matches any word
// by its beginning. Quoting keeps words such as AND from acting as operators.
// Fillers only count if there is nothing else.
func matchExpression(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	useful := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return slices.Contains(fillers, strings.ToLower(w)) })
	if len(useful) > 0 {
		words = useful
	}
	for i, w := range words {
		words[i] = `"` + w + `"*`
	}
	return strings.Join(words, " OR ")
}
