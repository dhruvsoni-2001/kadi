// Package store keeps the knowledge graph in one encrypted SQLite file.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	sqlite3 "github.com/WissCore/go-sqlcipher/v4"

	"github.com/dhruvsoni-2001/kadi/internal/store/sqlitevec"
)

// KeySize is the length of a database key in bytes.
const KeySize = 32

const (
	schemaVersion = 1
	driverName    = "kadi-sqlcipher"
	maxReaders    = 4
)

//go:embed schema.sql
var schema string

func init() {
	sql.Register(driverName, &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		// Pages are decrypted when they enter the cache. SQLite's default of 2 MB
		// makes large graphs decrypt the same pages again and again. This is the
		// limit for each connection, 64 MB, and is used only as needed.
		_, err := c.Exec(`PRAGMA cache_size = -65536`, nil)
		return err
	}})
}

// Errors that callers can test for.
var (
	ErrKey      = errors.New("wrong key, or the file is damaged or not a kadi database")
	ErrNotFound = errors.New("not found")
)

// Store is an open graph database. It is safe for concurrent use.
type Store struct {
	// SQLite allows one writer at a time, so writes share one connection. Reads
	// use others and see the last committed state while a write is running.
	writer *sql.DB
	reader *sql.DB
}

// Open opens the database at path, creating it if needed. The key must be
// KeySize random bytes, not a password.
func Open(ctx context.Context, path string, key []byte) (*Store, error) {
	s, err := open(ctx, path, key)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	return s, nil
}

func open(ctx context.Context, path string, key []byte) (*Store, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("key is %d bytes, want %d", len(key), KeySize)
	}
	if err := sqlitevec.Register(); err != nil {
		return nil, err
	}
	// Create the file first so that only the current user can read it. On Windows,
	// the folder's permissions apply instead.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}

	writer, err := sql.Open(driverName, dataSource(path, key, url.Values{
		"_journal_mode": {"WAL"},
		"_txlock":       {"immediate"},
	}))
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	if err := prepare(ctx, writer); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader, err := sql.Open(driverName, dataSource(path, key, url.Values{"_query_only": {"1"}}))
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)
	return &Store{writer: writer, reader: reader}, nil
}

// dataSource builds the driver's connection string. The key is written as hex,
// so it can't break out of the PRAGMA statement the driver builds from it.
func dataSource(path string, key []byte, options url.Values) string {
	options.Set("_pragma_key", "x'"+hex.EncodeToString(key)+"'")
	options.Set("_foreign_keys", "1")
	options.Set("_busy_timeout", "5000")
	return "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath() + "?" + options.Encode()
}

// prepare checks the key and the encryption, and creates the schema if needed.
func prepare(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%v)", ErrKey, err)
	}
	// Refuse to continue if the library would write plain text.
	var encrypted string
	if err := db.QueryRowContext(ctx, `PRAGMA cipher_status`).Scan(&encrypted); err != nil || encrypted != "1" {
		return fmt.Errorf("encryption is not active (status %q, error %v)", encrypted, err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // does nothing after a commit
	// Read the version again: another process may have just created the schema.
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("the database has version %d, but this kadi supports up to %d", version, schemaVersion)
	}
	if version == schemaVersion {
		return nil
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}

// Backup writes a complete copy of the database to path, which must not exist.
// The copy is encrypted with the same key. To restore it, open it.
func (s *Store) Backup(ctx context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("back up store: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("back up store: %w", err)
	}
	if _, err := s.writer.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return errors.Join(fmt.Errorf("back up store: %w", err), os.Remove(path))
	}
	return nil
}

// update runs fn in a write transaction.
func (s *Store) update(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // does nothing after a commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
