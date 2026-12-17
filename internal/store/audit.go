package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrAudit means that the audit log was changed outside kadi.
var ErrAudit = errors.New("the audit log was changed")

// AuditEntry records one request. Request must already be free of secrets.
type AuditEntry struct {
	At       time.Time // the zero value means now
	Actor    string
	Action   string
	Request  string
	Decision string
	Nodes    int
	Tokens   int
}

// AuditHead identifies the newest entry. Keep a copy outside the database to
// prove later that nothing up to that point was changed.
type AuditHead struct {
	Entries int64
	Hash    string
}

// AppendAudit adds an entry that includes the hash of the one before it.
func (s *Store) AppendAudit(ctx context.Context, e AuditEntry) error {
	err := s.update(ctx, func(tx *sql.Tx) error {
		var id int64
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT id, hash FROM audit ORDER BY id DESC LIMIT 1`).Scan(&id, &previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if e.At.IsZero() {
			e.At = time.Now()
		}
		at := e.At.UTC().Format(time.RFC3339Nano)
		hash, err := auditHash(id+1, at, e, previous)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO audit
			(id, at, actor, action, request, decision, nodes, tokens, previous, hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id+1, at, e.Actor, e.Action, e.Request, e.Decision, e.Nodes, e.Tokens, previous, hash)
		return err
	})
	if err != nil {
		return fmt.Errorf("append audit entry: %w", err)
	}
	return nil
}

// VerifyAudit checks every entry and returns the newest one. It returns ErrAudit
// if an entry was changed, removed or reordered.
//
// Someone who has the database key and knows this format could rebuild the whole
// log. Comparing the result with an AuditHead kept elsewhere detects that too.
func (s *Store) VerifyAudit(ctx context.Context) (AuditHead, error) {
	var head AuditHead
	err := s.view(ctx, func(tx *sql.Tx) error {
		// SQLite remembers the highest ID ever used, which reveals entries
		// removed from the end.
		var last int64
		err := tx.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = 'audit'`).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, at, actor, action, request, decision, nodes, tokens, previous, hash FROM audit ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var at, previous, stored string
			var e AuditEntry
			if err := rows.Scan(&id, &at, &e.Actor, &e.Action, &e.Request, &e.Decision, &e.Nodes, &e.Tokens, &previous, &stored); err != nil {
				return err
			}
			want, err := auditHash(head.Entries+1, at, e, head.Hash)
			if err != nil {
				return err
			}
			if id != head.Entries+1 || previous != head.Hash || stored != want {
				return fmt.Errorf("%w at entry %d", ErrAudit, head.Entries+1)
			}
			head = AuditHead{Entries: id, Hash: stored}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if head.Entries != last {
			return fmt.Errorf("%w: entries after %d are missing", ErrAudit, head.Entries)
		}
		return nil
	})
	if err != nil {
		return AuditHead{}, fmt.Errorf("verify audit log: %w", err)
	}
	return head, nil
}

// auditHash uses JSON so that field boundaries are part of what is hashed.
func auditHash(id int64, at string, e AuditEntry, previous string) (string, error) {
	data, err := json.Marshal([]any{id, at, e.Actor, e.Action, e.Request, e.Decision, e.Nodes, e.Tokens, previous})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
