package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Step is one call in a flow.
type Step struct {
	Depth int  // 1 for calls made by the starting node
	Call  Edge // where the call is written, and when it runs
	// Node is the function being called, or nil if it is not in the graph.
	Node *Node
	// Repeated is set when the calls inside Node are already listed earlier in
	// the flow, or Node is still running (recursion), so they are not repeated.
	Repeated bool
}

// Flow lists what runs after the node start, in order: each call is followed by
// the calls it makes itself. Steps whose Timing is not Now, or that have a
// Condition, may run later or not at all. Flow stops at maxDepth levels and
// maxSteps steps, and then reports truncated.
func (s *Store) Flow(ctx context.Context, start string, maxDepth, maxSteps int) (steps []Step, truncated bool, err error) {
	err = s.view(ctx, func(tx *sql.Tx) error {
		if _, err := nodeIn(ctx, tx, start); err != nil {
			return err
		}
		query, err := tx.PrepareContext(ctx, selectTargets)
		if err != nil {
			return err
		}
		defer query.Close()
		listed := map[string]bool{}
		var walk func(key string, depth int) error
		walk = func(key string, depth int) error {
			calls, err := targetsInOrder(ctx, query, key, Calls)
			if err != nil {
				return err
			}
			if depth > maxDepth {
				truncated = truncated || len(calls) > 0
				return nil
			}
			listed[key] = true
			for _, c := range calls {
				if len(steps) == maxSteps {
					truncated = true
					return nil
				}
				repeated := listed[c.edge.Target]
				steps = append(steps, Step{Depth: depth, Call: c.edge, Node: c.node, Repeated: repeated})
				if c.node == nil || repeated {
					continue
				}
				if err := walk(c.edge.Target, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		return walk(start, 1)
	})
	if err != nil {
		return nil, false, fmt.Errorf("flow from %q: %w", start, err)
	}
	return steps, truncated, nil
}

// Loaded is a node in load order.
type Loaded struct {
	Node Node
	// Cycle is set when the node imports something that was still loading, so
	// the order between them depends on the language.
	Cycle bool
}

// LoadOrder lists what is loaded when start is loaded, first to last: everything
// a node imports comes before the node itself. Imports that are not in the graph
// are left out. It returns an error if there are more than limit nodes.
func (s *Store) LoadOrder(ctx context.Context, start string, limit int) ([]Loaded, error) {
	var order []Loaded
	err := s.view(ctx, func(tx *sql.Tx) error {
		first, err := nodeIn(ctx, tx, start)
		if err != nil {
			return err
		}
		query, err := tx.PrepareContext(ctx, selectTargets)
		if err != nil {
			return err
		}
		defer query.Close()
		const loading, done = 1, 2
		state := map[string]int{}
		var visit func(n Node) error
		visit = func(n Node) error {
			if len(state) == limit {
				return fmt.Errorf("more than %d nodes", limit)
			}
			state[n.Key] = loading
			imports, err := targetsInOrder(ctx, query, n.Key, Imports)
			if err != nil {
				return err
			}
			cycle := false
			for _, i := range imports {
				switch {
				case i.node == nil || state[i.edge.Target] == done:
				case state[i.edge.Target] == loading:
					cycle = true
				default:
					if err := visit(*i.node); err != nil {
						return err
					}
				}
			}
			state[n.Key] = done
			order = append(order, Loaded{n, cycle})
			return nil
		}
		return visit(first)
	})
	if err != nil {
		return nil, fmt.Errorf("load order of %q: %w", start, err)
	}
	return order, nil
}

type target struct {
	edge Edge
	node *Node
}

// selectTargets finds the edges that leave a node, in the order they run.
const selectTargets = `SELECT
		coalesce(n.key, ''), coalesce(n.kind, ''), coalesce(n.name, ''), coalesce(n.qualified_name, ''),
		coalesce(n.signature, ''), coalesce(n.doc, ''), coalesce(n.start_line, 0), coalesce(n.end_line, 0),
		coalesce(n.entry, ''), coalesce(f.repo, ''), coalesce(f.path, ''),
		e.target_key, e.seq, e.line, e.col, e.condition, e.in_loop, e.timing, e.certainty, e.method
	FROM nodes s JOIN edges e ON e.source_id = s.id
	LEFT JOIN nodes n ON n.key = e.target_key
	LEFT JOIN files f ON f.id = n.file_id
	WHERE s.key = ? AND e.relation = ?
	ORDER BY e.seq, e.line, e.col, e.id`

// targetsInOrder runs selectTargets. A target's node is nil if it is not in the
// graph.
func targetsInOrder(ctx context.Context, query *sql.Stmt, key string, relation Relation) ([]target, error) {
	rows, err := query.QueryContext(ctx, key, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []target
	for rows.Next() {
		e := Edge{Source: key, Relation: relation}
		n, err := scanNode(rows, &e.Target, &e.Seq, &e.Line, &e.Column, &e.Condition, &e.InLoop, &e.Timing, &e.Certainty, &e.Method)
		if err != nil {
			return nil, err
		}
		t := target{edge: e}
		if n.Key != "" {
			t.node = &n
		}
		targets = append(targets, t)
	}
	return targets, rows.Err()
}
