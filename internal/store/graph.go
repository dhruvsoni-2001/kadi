package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
)

// Direction is the way to follow edges.
type Direction int

const (
	Out Direction = iota // from a node to what it uses
	In                   // from a node to what uses it
)

// Reached is a node found by Reach, with its distance from the start.
type Reached struct {
	Node     Node
	Distance int
}

// Reach returns the nodes connected to key within depth steps, nearest first.
// With In and Calls, it answers "what could break if I change this?". It stops
// at limit nodes and then reports truncated. No relations means all of them.
func (s *Store) Reach(ctx context.Context, key string, dir Direction, depth, limit int, relations ...Relation) (found []Reached, truncated bool, err error) {
	err = s.view(ctx, func(tx *sql.Tx) error {
		if _, err := nodeIn(ctx, tx, key); err != nil {
			return err
		}
		seen := map[string]bool{key: true}
		frontier := []string{key}
		for distance := 1; distance <= depth && len(frontier) > 0; distance++ {
			links, err := linksFrom(ctx, tx, frontier, dir, relations)
			if err != nil {
				return err
			}
			frontier = nil
			for _, l := range links {
				if seen[l.node.Key] {
					continue
				}
				if len(found) == limit {
					truncated = true
					return nil
				}
				seen[l.node.Key] = true
				found = append(found, Reached{l.node, distance})
				frontier = append(frontier, l.node.Key)
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("reach from %q: %w", key, err)
	}
	return found, truncated, nil
}

// Path returns the nodes on a shortest path from one node to another, including
// both. It returns ErrNotFound if there is none within maxDepth steps.
func (s *Store) Path(ctx context.Context, from, to string, maxDepth int, relations ...Relation) ([]Node, error) {
	var path []Node
	err := s.view(ctx, func(tx *sql.Tx) error {
		start, err := nodeIn(ctx, tx, from)
		if err != nil {
			return err
		}
		nodes := map[string]Node{from: start}
		previous := map[string]string{}
		frontier := []string{from}
		for depth := 0; ; depth++ {
			if end, ok := nodes[to]; ok {
				path = []Node{end}
				for key := to; key != from; {
					key = previous[key]
					path = append(path, nodes[key])
				}
				slices.Reverse(path)
				return nil
			}
			if depth == maxDepth || len(frontier) == 0 {
				return ErrNotFound
			}
			links, err := linksFrom(ctx, tx, frontier, Out, relations)
			if err != nil {
				return err
			}
			frontier = nil
			for _, l := range links {
				if _, ok := nodes[l.node.Key]; ok {
					continue
				}
				nodes[l.node.Key] = l.node
				previous[l.node.Key] = l.from
				frontier = append(frontier, l.node.Key)
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("path from %q to %q: %w", from, to, err)
	}
	return path, nil
}

// view runs fn in one read transaction, so that all its queries see the same
// graph.
func (s *Store) view(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.reader.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(tx)
}

func nodeIn(ctx context.Context, tx *sql.Tx, key string) (Node, error) {
	return scanNode(tx.QueryRowContext(ctx, selectNode, key))
}

type link struct {
	from string
	node Node
}

// linksFrom returns the distinct neighbours of keys in a fixed order.
func linksFrom(ctx context.Context, tx *sql.Tx, keys []string, dir Direction, relations []Relation) ([]link, error) {
	keyList, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	relationList, err := json.Marshal(relations)
	if err != nil {
		return nil, err
	}
	query := `SELECT DISTINCT ` + nodeColumns + `, k.value AS start
		FROM json_each(?1) k
		JOIN nodes s ON s.key = k.value
		JOIN edges e ON e.source_id = s.id
		JOIN nodes n ON n.key = e.target_key`
	if dir == In {
		query = `SELECT DISTINCT ` + nodeColumns + `, k.value AS start
		FROM json_each(?1) k
		JOIN edges e ON e.target_key = k.value
		JOIN nodes n ON n.id = e.source_id`
	}
	rows, err := tx.QueryContext(ctx, query+`
		JOIN files f ON f.id = n.file_id
		WHERE ?2 OR e.relation IN (SELECT value FROM json_each(?3))
		ORDER BY n.key, start`, string(keyList), len(relations) == 0, string(relationList))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []link
	for rows.Next() {
		var l link
		if l.node, err = scanNode(rows, &l.from); err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, rows.Err()
}
