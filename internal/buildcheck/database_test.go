package buildcheck

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/store/sqlitevec"
)

const marker = "kadi_plaintext_marker"

func newKey(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(key)
}

// openDB opens path with a raw 256-bit key. The key is always hex, so it can't
// break out of the PRAGMA statement the driver builds.
func openDB(t *testing.T, path, key string) *sql.DB {
	t.Helper()
	if err := sqlitevec.Register(); err != nil {
		t.Fatal(err)
	}
	q := url.Values{}
	if key != "" {
		q.Set("_pragma_key", "x'"+key+"'")
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// createDB writes the marker to a normal table, a keyword index and a vector
// index, then closes the database so everything is on disk.
func createDB(t *testing.T, path, key string) {
	t.Helper()
	db := openDB(t, path, key)
	mustExec(t, db, `CREATE TABLE nodes(id INTEGER PRIMARY KEY, name TEXT)`)
	mustExec(t, db, `INSERT INTO nodes(id, name) VALUES (1, ?)`, marker)
	mustExec(t, db, `CREATE VIRTUAL TABLE words USING fts5(name)`)
	mustExec(t, db, `INSERT INTO words(rowid, name) VALUES (1, ?), (2, 'other')`, marker)
	mustExec(t, db, `CREATE VIRTUAL TABLE vectors USING vec0(embedding float[3])`)
	mustExec(t, db, `INSERT INTO vectors(rowid, embedding) VALUES (1, '[1,0,0]'), (2, '[0,1,0]')`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSearchInEncryptedDatabase(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "graph.db"), newKey(t)
	createDB(t, path, key)
	db := openDB(t, path, key)

	var cipher, vec string
	if err := db.QueryRowContext(t.Context(), `PRAGMA cipher_version`).Scan(&cipher); err != nil {
		t.Fatalf("SQLCipher is missing: %v", err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT vec_version()`).Scan(&vec); err != nil {
		t.Fatalf("sqlite-vec is missing: %v", err)
	}
	t.Logf("SQLCipher %s, sqlite-vec %s", cipher, vec)

	var id int
	if err := db.QueryRowContext(t.Context(), `SELECT rowid FROM words WHERE words MATCH ?`, marker).Scan(&id); err != nil || id != 1 {
		t.Errorf("keyword search: id %d, error %v", id, err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT rowid FROM vectors WHERE embedding MATCH '[0.1,0.9,0]' AND k = 1`).Scan(&id); err != nil || id != 2 {
		t.Errorf("vector search: id %d, error %v", id, err)
	}
}

func TestFileIsEncrypted(t *testing.T) {
	dir := t.TempDir()
	plain, secret := filepath.Join(dir, "plain.db"), filepath.Join(dir, "secret.db")
	createDB(t, plain, "")
	createDB(t, secret, newKey(t))

	// The plain file proves that the marker would be found if it were there.
	for _, tt := range []struct {
		path    string
		visible bool
	}{{plain, true}, {secret, false}} {
		data, err := os.ReadFile(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{marker, "SQLite format 3"} {
			if got := bytes.Contains(data, []byte(text)); got != tt.visible {
				t.Errorf("%s contains %q = %v, want %v", filepath.Base(tt.path), text, got, tt.visible)
			}
		}
	}
}

func TestWrongKeyIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.db")
	createDB(t, path, newKey(t))
	for name, key := range map[string]string{"wrong key": newKey(t), "no key": ""} {
		t.Run(name, func(t *testing.T) {
			var n int
			if err := openDB(t, path, key).QueryRowContext(t.Context(), `SELECT count(*) FROM nodes`).Scan(&n); err == nil {
				t.Fatal("the database opened")
			}
		})
	}
}

func TestChangedFileIsRejected(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "graph.db"), newKey(t)
	createDB(t, path, key)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[100] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := openDB(t, path, key).QueryRowContext(t.Context(), `SELECT count(*) FROM nodes`).Scan(&n); err == nil {
		t.Fatal("a changed database opened")
	}
}
