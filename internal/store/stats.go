package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Count is how many there are of something.
type Count struct {
	Name  string
	Count int
}

// Used is a node and how many others call it.
type Used struct {
	Node    Node
	Callers int
}

// Stats describes everything in a store, with the largest numbers first.
type Stats struct {
	Files    []Count // by language
	Nodes    []Count // by kind
	MostUsed []Used
}

// Stats returns counts and the most used functions, at most top of them.
func (s *Store) Stats(ctx context.Context, top int) (Stats, error) {
	var stats Stats
	err := s.view(ctx, func(tx *sql.Tx) error {
		var err error
		if stats.Files, err = counts(ctx, tx, `SELECT language, count(*) FROM files GROUP BY 1 ORDER BY 2 DESC, 1`); err != nil {
			return err
		}
		if stats.Nodes, err = counts(ctx, tx, `SELECT kind, count(*) FROM nodes GROUP BY 1 ORDER BY 2 DESC, 1`); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `WITH used AS (
				SELECT target_key, count(DISTINCT source_id) AS callers FROM edges
				WHERE relation = ? AND target_key IN (SELECT key FROM nodes) GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT ?)
			SELECT `+nodeColumns+`, callers FROM used JOIN nodes n ON n.key = used.target_key JOIN files f ON f.id = n.file_id
			ORDER BY callers DESC, n.key`, Calls, top)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u Used
			if u.Node, err = scanNode(rows, &u.Callers); err != nil {
				return err
			}
			stats.MostUsed = append(stats.MostUsed, u)
		}
		return rows.Err()
	})
	if err != nil {
		return Stats{}, fmt.Errorf("stats: %w", err)
	}
	return stats, nil
}

func counts(ctx context.Context, tx *sql.Tx, query string) ([]Count, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Count
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Name, &c.Count); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// AuditEntries returns the newest entries, newest first.
func (s *Store) AuditEntries(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT at, actor, action, request, decision, nodes, tokens FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("audit entries: %w", err)
	}
	defer rows.Close()
	var entries []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var at string
		if err := rows.Scan(&at, &e.Actor, &e.Action, &e.Request, &e.Decision, &e.Nodes, &e.Tokens); err != nil {
			return nil, fmt.Errorf("audit entries: %w", err)
		}
		if e.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, fmt.Errorf("audit entries: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit entries: %w", err)
	}
	return entries, nil
}
