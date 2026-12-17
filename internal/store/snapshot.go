package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Snapshot is the whole graph at one moment, with only the start of each text.
type Snapshot struct {
	Nodes []Node // in the order of their keys; Doc is cut short and Signature empty
	Links []Link
}

// Link says how often one node refers to another. From and To are positions in
// Snapshot.Nodes.
type Link struct {
	From, To int
	Relation Relation
	Count    int
}

// Snapshot returns every node and every link between two of them. Links to code
// that is not in the graph are left out.
func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	var graph Snapshot
	err := s.view(ctx, func(tx *sql.Tx) error {
		position := map[int64]int{}
		rows, err := tx.QueryContext(ctx, `SELECT n.id, n.key, n.kind, n.name, n.qualified_name, n.start_line, n.end_line, n.entry, substr(n.doc, 1, 200), f.repo, f.path
			FROM nodes n JOIN files f ON f.id = n.file_id ORDER BY n.key`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var n Node
			if err := rows.Scan(&id, &n.Key, &n.Kind, &n.Name, &n.QualifiedName, &n.StartLine, &n.EndLine, &n.Entry, &n.Doc, &n.Repo, &n.Path); err != nil {
				return err
			}
			position[id] = len(graph.Nodes)
			graph.Nodes = append(graph.Nodes, n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		links, err := tx.QueryContext(ctx, `SELECT e.source_id, n.id, e.relation, count(*)
			FROM edges e JOIN nodes n ON n.key = e.target_key GROUP BY 1, 2, 3`)
		if err != nil {
			return err
		}
		defer links.Close()
		for links.Next() {
			var from, to int64
			var l Link
			if err := links.Scan(&from, &to, &l.Relation, &l.Count); err != nil {
				return err
			}
			l.From, l.To = position[from], position[to]
			graph.Links = append(graph.Links, l)
		}
		return links.Err()
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("snapshot: %w", err)
	}
	return graph, nil
}
