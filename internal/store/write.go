package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
)

// ReplaceFiles stores the graphs of the given files in one transaction, removing
// whatever was stored for those files before, including their vectors.
func (s *Store) ReplaceFiles(ctx context.Context, graphs ...FileGraph) error {
	err := s.update(ctx, func(tx *sql.Tx) error {
		// Delete every file first, so a symbol can move between them.
		for _, g := range graphs {
			if _, err := deleteFile(ctx, tx, g.File.Repo, g.File.Path); err != nil {
				return err
			}
		}
		// Node IDs only grow within a transaction that adds nodes, so everything
		// above this one is new.
		var last int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM nodes`).Scan(&last); err != nil {
			return err
		}
		nodes, err := tx.PrepareContext(ctx, `INSERT INTO nodes
			(file_id, key, kind, name, qualified_name, signature, doc, start_line, end_line, entry, words)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer nodes.Close()
		edges, err := tx.PrepareContext(ctx, `INSERT INTO edges
			(source_id, relation, target_key, seq, line, col, condition, in_loop, timing, certainty, method)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer edges.Close()
		for _, g := range graphs {
			if err := insertGraph(ctx, tx, nodes, edges, g); err != nil {
				return fmt.Errorf("%s: %w", g.File.Path, err)
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO node_search (rowid, name, qualified_name, words, signature, doc)
			SELECT id, name, qualified_name, words, signature, doc FROM nodes WHERE id > ?`, last)
		return err
	})
	if err != nil {
		return fmt.Errorf("replace files: %w", err)
	}
	return nil
}

func insertGraph(ctx context.Context, tx *sql.Tx, nodes, edges *sql.Stmt, g FileGraph) error {
	f := g.File
	if f.Repo == "" || f.Path == "" {
		return errors.New("a file needs a repo and a path")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// For a context that can be cancelled, the driver starts a goroutine for
	// every row. Checking once per file is enough.
	ctx = context.WithoutCancel(ctx)
	res, err := tx.ExecContext(ctx, `INSERT INTO files (repo, path, hash, language, size, level) VALUES (?, ?, ?, ?, ?, ?)`,
		f.Repo, f.Path, f.Hash, f.Language, f.Size, f.Level)
	if err != nil {
		return err
	}
	fileID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	ids := make(map[string]int64, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.Key == "" {
			return fmt.Errorf("node %q has no key", n.Name)
		}
		res, err := nodes.ExecContext(ctx, fileID, n.Key, n.Kind, n.Name, n.QualifiedName, n.Signature, n.Doc,
			n.StartLine, n.EndLine, n.Entry, SplitWords(n.Name))
		if err != nil {
			return fmt.Errorf("node %q: %w", n.Key, err)
		}
		if ids[n.Key], err = res.LastInsertId(); err != nil {
			return err
		}
	}
	for _, e := range g.Edges {
		source, ok := ids[e.Source]
		if !ok {
			return fmt.Errorf("edge starts at %q, which is not in this file", e.Source)
		}
		if e.Relation == "" || e.Target == "" {
			return fmt.Errorf("edge from %q needs a relation and a target", e.Source)
		}
		if e.Timing == "" {
			e.Timing = Now
		}
		if e.Certainty == "" {
			e.Certainty = Certain
		}
		if _, err := edges.ExecContext(ctx, source, e.Relation, e.Target, e.Seq, e.Line, e.Column,
			e.Condition, e.InLoop, e.Timing, e.Certainty, e.Method); err != nil {
			return fmt.Errorf("edge from %q to %q: %w", e.Source, e.Target, err)
		}
	}
	return nil
}

// DeleteFile removes a file with its nodes, their outgoing edges and their
// search entries. Edges that point to it from other files become unresolved.
func (s *Store) DeleteFile(ctx context.Context, repo, path string) error {
	err := s.update(ctx, func(tx *sql.Tx) error {
		found, err := deleteFile(ctx, tx, repo, path)
		if err == nil && !found {
			err = ErrNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("delete file %s: %w", path, err)
	}
	return nil
}

// deleteFile is the only place that deletes nodes, because the search index must
// be told the old text first.
func deleteFile(ctx context.Context, tx *sql.Tx, repo, path string) (found bool, err error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO node_search
			(node_search, rowid, name, qualified_name, words, signature, doc)
		SELECT 'delete', n.id, n.name, n.qualified_name, n.words, n.signature, n.doc
		FROM nodes n JOIN files f ON f.id = n.file_id WHERE f.repo = ? AND f.path = ?`, repo, path); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM files WHERE repo = ? AND path = ?`, repo, path)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FileHashes returns the content hash of every file in repo, by path.
func (s *Store) FileHashes(ctx context.Context, repo string) (map[string]string, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT path, hash FROM files WHERE repo = ?`, repo)
	if err != nil {
		return nil, fmt.Errorf("file hashes: %w", err)
	}
	defer rows.Close()
	hashes := map[string]string{}
	for rows.Next() {
		var path, hash string
		if err := rows.Scan(&path, &hash); err != nil {
			return nil, fmt.Errorf("file hashes: %w", err)
		}
		hashes[path] = hash
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("file hashes: %w", err)
	}
	return hashes, nil
}

// SetVectors stores embeddings by node key. Every vector in a database must come
// from the same model and have the same size.
func (s *Store) SetVectors(ctx context.Context, model string, vectors map[string][]float32) error {
	if len(vectors) == 0 {
		return nil
	}
	err := s.update(ctx, func(tx *sql.Tx) error {
		var storedModel string
		var size int
		err := tx.QueryRowContext(ctx, `SELECT name, size FROM vector_model`).Scan(&storedModel, &size)
		if errors.Is(err, sql.ErrNoRows) {
			for _, v := range vectors {
				size = len(v)
				break
			}
			storedModel = model
			err = createVectorTable(ctx, tx, model, size)
		}
		if err != nil {
			return err
		}
		if model != storedModel {
			return fmt.Errorf("the database uses model %q, not %q", storedModel, model)
		}
		for key, v := range vectors {
			if len(v) != size {
				return fmt.Errorf("vector for %q has size %d, want %d", key, len(v), size)
			}
			var id int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM nodes WHERE key = ?`, key).Scan(&id); errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("node %q: %w", key, ErrNotFound)
			} else if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM node_vectors WHERE rowid = ?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO node_vectors (rowid, embedding) VALUES (?, vec_int8(?))`, id, encodeVector(v)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("set vectors: %w", err)
	}
	return nil
}

// UseModel prepares the database for vectors from model. Vectors from another
// model are removed, because the two can't be compared.
func (s *Store) UseModel(ctx context.Context, model string, size int) error {
	err := s.update(ctx, func(tx *sql.Tx) error {
		var stored string
		err := tx.QueryRowContext(ctx, `SELECT name FROM vector_model`).Scan(&stored)
		if err == nil && stored == model {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, statement := range []string{
			`DROP TRIGGER IF EXISTS nodes_vectors_delete`, `DROP TABLE IF EXISTS node_vectors`, `DELETE FROM vector_model`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return createVectorTable(ctx, tx, model, size)
	})
	if err != nil {
		return fmt.Errorf("use model %q: %w", model, err)
	}
	return nil
}

func createVectorTable(ctx context.Context, tx *sql.Tx, model string, size int) error {
	if size == 0 {
		return errors.New("vectors are empty")
	}
	// A column size can't be a parameter. It is an int, so it is safe to format.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(
		`CREATE VIRTUAL TABLE node_vectors USING vec0(embedding int8[%d] distance_metric=cosine)`, size)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TRIGGER nodes_vectors_delete AFTER DELETE ON nodes BEGIN
		DELETE FROM node_vectors WHERE rowid = old.id; END`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO vector_model (id, name, size) VALUES (1, ?, ?)`, model, size)
	return err
}

// encodeVector stores each number in one byte, which makes vectors four times
// smaller and faster to read. The largest becomes 127. Comparing by angle
// ignores the length of a vector, so nothing else needs to be kept.
func encodeVector(v []float32) []byte {
	var largest float64
	for _, x := range v {
		largest = max(largest, math.Abs(float64(x)))
	}
	b := make([]byte, len(v))
	if largest > 0 {
		for i, x := range v {
			b[i] = byte(int8(math.Round(float64(x) / largest * 127)))
		}
	}
	return b
}

// SplitWords breaks a name such as parseHTTPRequest into "parse HTTP Request",
// so that searching for "request" finds it.
func SplitWords(name string) string {
	var b strings.Builder
	r := []rune(name)
	for i, c := range r {
		if i > 0 && unicode.IsUpper(c) &&
			(!unicode.IsUpper(r[i-1]) || i+1 < len(r) && unicode.IsLower(r[i+1])) {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}
