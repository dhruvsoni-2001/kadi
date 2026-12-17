package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func newKey(t testing.TB) []byte {
	t.Helper()
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func openAt(t testing.TB, path string, key []byte) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t testing.TB) *Store {
	t.Helper()
	return openAt(t, filepath.Join(t.TempDir(), "graph.db"), newKey(t))
}

func replace(t testing.TB, s *Store, graphs ...FileGraph) {
	t.Helper()
	if err := s.ReplaceFiles(t.Context(), graphs...); err != nil {
		t.Fatal(err)
	}
}

// file builds a graph with one function node for each name, keyed by name.
func file(path string, names []string, edges ...Edge) FileGraph {
	g := FileGraph{File: File{Repo: "app", Path: path, Hash: "h-" + path, Language: "go", Level: 2}, Edges: edges}
	for _, name := range names {
		g.Nodes = append(g.Nodes, Node{Key: name, Kind: "function", Name: name})
	}
	return g
}

func call(source, target string, seq int) Edge {
	return Edge{Source: source, Relation: Calls, Target: target, Seq: seq}
}

func count(t *testing.T, s *Store, query string) int {
	t.Helper()
	var n int
	if err := s.reader.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func keys(nodes []Node) []string {
	var out []string
	for _, n := range nodes {
		out = append(out, n.Key)
	}
	return out
}

func wantEqual(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", name, got, want)
	}
}

func TestDataIsEncryptedOnDisk(t *testing.T) {
	// The folder name checks that special characters in a path are handled.
	dir := filepath.Join(t.TempDir(), "my repo #1 100%")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "graph.db")
	s := openAt(t, path, newKey(t))
	replace(t, s, file("a.go", []string{"plaintextMarker"}))

	// Check while the store is open, so that the write-ahead log exists too.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 2 {
		t.Fatalf("found %d files, want the database and its log", len(entries))
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"plaintextMarker", "SQLite format 3", "CREATE TABLE"} {
			if bytes.Contains(data, []byte(text)) {
				t.Errorf("%s contains %q in plain text", e.Name(), text)
			}
		}
	}
}

func TestOpenRejectsBadKeysAndFiles(t *testing.T) {
	dir, key := t.TempDir(), newKey(t)
	path := filepath.Join(dir, "graph.db")
	if err := openAt(t, path, key).Close(); err != nil {
		t.Fatal(err)
	}
	notDatabase := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notDatabase, bytes.Repeat([]byte("hello "), 2000), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, path string
		key        []byte
		want       error
	}{
		{"wrong key", path, newKey(t), ErrKey},
		{"not a database", notDatabase, key, ErrKey},
		{"short key", path, key[:16], nil},
		{"no key", path, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Open(t.Context(), tt.path, tt.key)
			if err == nil {
				s.Close()
				t.Fatal("the store opened")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
	openAt(t, path, key) // failed attempts must not damage the file
}

func TestOpenRejectsNewerVersion(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "graph.db"), newKey(t)
	s := openAt(t, path, key)
	if _, err := s.writer.ExecContext(t.Context(), `PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err := Open(t.Context(), path, key); err == nil {
		s.Close()
		t.Fatal("a database from a newer kadi opened")
	}
}

func TestReplaceFileLeavesNothingBehind(t *testing.T) {
	s := newStore(t)
	replace(t, s, file("a.go", []string{"oldName"}, call("oldName", "x", 1)))
	if err := s.SetVectors(t.Context(), "m", map[string][]float32{"oldName": {1, 0}}); err != nil {
		t.Fatal(err)
	}
	replace(t, s, file("a.go", []string{"newName"}))

	if _, err := s.Node(t.Context(), "oldName"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old node: error = %v, want ErrNotFound", err)
	}
	for table, want := range map[string]int{"files": 1, "nodes": 1, "edges": 0, "node_vectors": 0} {
		if got := count(t, s, `SELECT count(*) FROM `+table); got != want {
			t.Errorf("%s has %d rows, want %d", table, got, want)
		}
	}
	if got := count(t, s, `SELECT count(*) FROM node_search WHERE node_search MATCH 'oldName'`); got != 0 {
		t.Error("the old name is still in the search index")
	}
	if err := s.DeleteFile(t.Context(), "app", "a.go"); err != nil {
		t.Fatal(err)
	}
	if got := count(t, s, `SELECT count(*) FROM nodes`); got != 0 {
		t.Errorf("%d nodes left after deleting the file", got)
	}
	if err := s.DeleteFile(t.Context(), "app", "a.go"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: error = %v, want ErrNotFound", err)
	}
}

func TestLinksSurviveWhenTargetIsIndexedAgain(t *testing.T) {
	s := newStore(t)
	a := file("a.go", []string{"a"}, call("a", "b", 1))
	b := file("b.go", []string{"b"})
	resolved := func() bool {
		t.Helper()
		steps, _, err := s.Flow(t.Context(), "a", 3, 10)
		if err != nil || len(steps) != 1 {
			t.Fatalf("flow = %v, error %v", steps, err)
		}
		return steps[0].Node != nil
	}
	replace(t, s, a)
	if resolved() {
		t.Error("the link is resolved before b exists")
	}
	replace(t, s, b)
	replace(t, s, b)
	if !resolved() {
		t.Error("the link is lost after indexing b again")
	}
	if err := s.DeleteFile(t.Context(), "app", "b.go"); err != nil {
		t.Fatal(err)
	}
	if resolved() {
		t.Error("the link is still resolved after deleting b")
	}
}

func TestFailedReplaceChangesNothing(t *testing.T) {
	s := newStore(t)
	replace(t, s, file("a.go", []string{"a"}))
	for name, bad := range map[string]FileGraph{
		"edge from another file": file("a.go", []string{"b"}, call("elsewhere", "b", 1)),
		"duplicate key":          file("a.go", []string{"b", "b"}),
		"unknown timing":         file("a.go", []string{"b"}, Edge{Source: "b", Relation: Calls, Target: "b", Timing: "soon"}),
		"no path":                file("", []string{"b"}),
	} {
		t.Run(name, func(t *testing.T) {
			if err := s.ReplaceFiles(t.Context(), bad); err == nil {
				t.Fatal("no error")
			}
			if _, err := s.Node(t.Context(), "a"); err != nil {
				t.Errorf("the old graph is gone: %v", err)
			}
		})
	}
}

func TestSymbolCanMoveBetweenFiles(t *testing.T) {
	s := newStore(t)
	replace(t, s, file("a.go", []string{"f"}), file("b.go", nil))
	replace(t, s, file("b.go", []string{"f"}), file("a.go", nil))
	n, err := s.Node(t.Context(), "f")
	if err != nil || n.Path != "b.go" {
		t.Errorf("f is in %q, error %v", n.Path, err)
	}
}

func TestFileHashes(t *testing.T) {
	s := newStore(t)
	other := file("a.go", nil)
	other.File.Repo = "other"
	replace(t, s, file("a.go", nil), file("b.go", nil), other)
	got, err := s.FileHashes(t.Context(), "app")
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, "hashes", got, map[string]string{"a.go": "h-a.go", "b.go": "h-b.go"})
}

func TestSearch(t *testing.T) {
	s := newStore(t)
	g := file("a.go", []string{"parseHTTPRequest", "sendEmail", "user_login"})
	g.Nodes[1].Doc = "Tells a customer about a request."
	g.Nodes[2].Kind = "route"
	replace(t, s, g)

	search := func(q Query) []string {
		t.Helper()
		results, err := s.Search(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range results {
			out = append(out, r.Node.Key)
		}
		return out
	}
	var none []string
	wantEqual(t, "vector before any are stored", search(Query{Vector: []float32{1}}), none)
	if err := s.SetVectors(t.Context(), "m", map[string][]float32{
		"parseHTTPRequest": {1, 0, 0}, "sendEmail": {0, 1, 0}, "user_login": {0, 0, 1},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		q    Query
		want []string
	}{
		{"word inside a name ranks above documentation", Query{Text: "request"}, []string{"parseHTTPRequest", "sendEmail"}},
		{"beginning of a word", Query{Text: "logi"}, []string{"user_login"}},
		{"kind filter", Query{Text: "request login", Kinds: []string{"route"}}, []string{"user_login"}},
		{"limit", Query{Text: "request", Limit: 1}, []string{"parseHTTPRequest"}},
		{"fillers are ignored", Query{Text: "How is the logi"}, []string{"user_login"}},
		{"only a filler", Query{Text: "about"}, []string{"sendEmail"}},
		{"query syntax is plain text", Query{Text: `" OR name:* NEAR( -`}, none},
		{"nothing to search for", Query{Text: "  ?! "}, none},
		{"meaning", Query{Vector: []float32{0, 0.1, 0.9}, Limit: 1}, []string{"user_login"}},
		{"meaning with kind filter", Query{Vector: []float32{1, 0, 0}, Kinds: []string{"route"}}, []string{"user_login"}},
		{"found both ways beats found once", Query{Text: "email", Vector: []float32{0, 0.1, 0.9}, Limit: 1}, []string{"sendEmail"}},
	} {
		t.Run(tt.name, func(t *testing.T) { wantEqual(t, "keys", search(tt.q), tt.want) })
	}
	if _, err := s.Search(t.Context(), Query{Vector: []float32{1}}); err == nil {
		t.Error("a vector of the wrong size was accepted")
	}
}

func TestSetVectorsRejectsMixedModels(t *testing.T) {
	s := newStore(t)
	replace(t, s, file("a.go", []string{"a"}))
	if err := s.SetVectors(t.Context(), "m", map[string][]float32{"a": {1, 2}}); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"model": s.SetVectors(t.Context(), "other", map[string][]float32{"a": {1, 2}}),
		"size":  s.SetVectors(t.Context(), "m", map[string][]float32{"a": {1}}),
		"node":  s.SetVectors(t.Context(), "m", map[string][]float32{"missing": {1, 2}}),
	} {
		if err == nil {
			t.Errorf("a different %s was accepted", name)
		}
	}
}

func TestUseModel(t *testing.T) {
	s := newStore(t)
	replace(t, s, file("a.go", []string{"a", "b"}))
	without := func(want ...string) {
		t.Helper()
		nodes, err := s.WithoutVectors(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, n := range nodes {
			keys = append(keys, n.Key)
		}
		wantEqual(t, "nodes without vectors", keys, want)
	}
	use := func(model string, size int) {
		t.Helper()
		if err := s.UseModel(t.Context(), model, size); err != nil {
			t.Fatal(err)
		}
	}
	use("m", 2)
	without("a", "b")
	if err := s.SetVectors(t.Context(), "m", map[string][]float32{"a": {1, 2}}); err != nil {
		t.Fatal(err)
	}
	use("m", 2) // the same model keeps its vectors
	without("b")

	results, err := s.Search(t.Context(), Query{Vector: []float32{1, 2}, Model: "other"})
	if err != nil || len(results) != 0 {
		t.Errorf("a vector of another model found %v, error %v", results, err)
	}
	use("other", 3)
	without("a", "b")
	if err := s.SetVectors(t.Context(), "other", map[string][]float32{"a": {1, 2, 3}}); err != nil {
		t.Fatal(err)
	}
	replace(t, s, file("a.go", []string{"a", "b"})) // a changed file needs new vectors
	without("a", "b")
}

func TestReachAndPath(t *testing.T) {
	s := newStore(t)
	// a -> b -> c -> a is a loop; d calls c; a also refers to d without calling it.
	replace(t, s,
		file("a.go", []string{"a", "b"}, call("a", "b", 1), call("a", "b", 2), call("b", "c", 1),
			Edge{Source: "a", Relation: "REFERENCES", Target: "d"}),
		file("b.go", []string{"c", "d"}, call("c", "a", 1), call("d", "c", 1)))

	for _, tt := range []struct {
		name      string
		key       string
		dir       Direction
		depth     int
		limit     int
		want      map[string]int
		truncated bool
	}{
		{"what a calls", "a", Out, 9, 99, map[string]int{"b": 1, "c": 2}, false},
		{"what calls c", "c", In, 1, 99, map[string]int{"b": 1, "d": 1}, false},
		{"what depends on c", "c", In, 9, 99, map[string]int{"b": 1, "d": 1, "a": 2}, false},
		{"limit", "c", In, 9, 1, map[string]int{"b": 1}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found, truncated, err := s.Reach(t.Context(), tt.key, tt.dir, tt.depth, tt.limit, Calls)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{}
			for _, r := range found {
				got[r.Node.Key] = r.Distance
			}
			wantEqual(t, "reached", got, tt.want)
			wantEqual(t, "truncated", truncated, tt.truncated)
		})
	}

	path, err := s.Path(t.Context(), "d", "b", 9, Calls)
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, "path", keys(path), []string{"d", "c", "a", "b"})
	path, err = s.Path(t.Context(), "a", "a", 9)
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, "path to itself", keys(path), []string{"a"})
	for name, f := range map[string]func() error{
		"too far":       func() error { _, err := s.Path(t.Context(), "d", "b", 2, Calls); return err },
		"not connected": func() error { _, err := s.Path(t.Context(), "a", "d", 9, Calls); return err },
		"unknown start": func() error { _, _, err := s.Reach(t.Context(), "zz", Out, 1, 1); return err },
	} {
		if err := f(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: error = %v, want ErrNotFound", name, err)
		}
	}
}

func TestFlowFollowsRunningOrder(t *testing.T) {
	s := newStore(t)
	// Edges are stored out of order on purpose. "log" is called twice.
	replace(t, s, file("a.go", []string{"main", "load", "serve", "log"},
		Edge{Source: "main", Relation: Calls, Target: "log", Seq: 4, Line: 3, Timing: Deferred},
		call("main", "serve", 3),
		Edge{Source: "main", Relation: Calls, Target: "load", Seq: 1, Line: 9, Condition: "cfg == nil"},
		call("main", "log", 2),
		Edge{Source: "serve", Relation: Calls, Target: "net.Listen", Seq: 1, InLoop: true, Certainty: Possible},
		call("serve", "serve", 2),
	))
	show := func(depth, limit int) ([]string, bool) {
		t.Helper()
		steps, truncated, err := s.Flow(t.Context(), "main", depth, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, st := range steps {
			out = append(out, fmt.Sprintf("%d %s %s %s known=%v repeated=%v loop=%v if=%q",
				st.Depth, st.Call.Target, st.Call.Timing, st.Call.Certainty, st.Node != nil, st.Repeated, st.Call.InLoop, st.Call.Condition))
		}
		return out, truncated
	}
	all := []string{
		`1 load now certain known=true repeated=false loop=false if="cfg == nil"`,
		`1 log now certain known=true repeated=false loop=false if=""`,
		`1 serve now certain known=true repeated=false loop=false if=""`,
		`2 net.Listen now possible known=false repeated=false loop=true if=""`,
		`2 serve now certain known=true repeated=true loop=false if=""`,
		`1 log deferred certain known=true repeated=true loop=false if=""`,
	}
	got, truncated := show(5, 50)
	wantEqual(t, "flow", got, all)
	wantEqual(t, "truncated", truncated, false)

	got, truncated = show(1, 50)
	wantEqual(t, "steps at depth 1", len(got), 4)
	wantEqual(t, "truncated by depth", truncated, true)

	got, truncated = show(5, 4)
	wantEqual(t, "first steps", got, all[:4])
	wantEqual(t, "truncated by steps", truncated, true)
}

func TestLoadOrder(t *testing.T) {
	s := newStore(t)
	imports := func(source, target string, seq int) Edge {
		return Edge{Source: source, Relation: Imports, Target: target, Seq: seq}
	}
	// main imports db then web; both need config; config and env need each other.
	replace(t, s, file("all", []string{"main", "db", "web", "config", "env"},
		imports("main", "web", 2), imports("main", "db", 1), imports("main", "fmt", 3),
		imports("db", "config", 1), imports("web", "config", 1),
		imports("config", "env", 1), imports("env", "config", 1)))
	order, err := s.LoadOrder(t.Context(), "main", 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range order {
		got = append(got, fmt.Sprint(l.Node.Key, " ", l.Cycle))
	}
	wantEqual(t, "order", got, []string{"env true", "config false", "db false", "web false", "main false"})
	if _, err := s.LoadOrder(t.Context(), "main", 2); err == nil {
		t.Error("the limit was ignored")
	}
}

func TestEntryPoints(t *testing.T) {
	s := newStore(t)
	g := file("a.go", []string{"main", "helper", "login"})
	g.Nodes[0].Entry = "main"
	g.Nodes[2].Entry = "route"
	replace(t, s, g)
	nodes, err := s.EntryPoints(t.Context(), "app")
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, "entry points", keys(nodes), []string{"main", "login"})
}

func TestBackupAndRestore(t *testing.T) {
	dir, key := t.TempDir(), newKey(t)
	s := openAt(t, filepath.Join(dir, "graph.db"), key)
	replace(t, s, file("a.go", []string{"keepMe"}))
	if err := s.SetVectors(t.Context(), "m", map[string][]float32{"keepMe": {1, 0}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendAudit(t.Context(), AuditEntry{Actor: "test"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backup's copy.db")
	if err := s.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(t.Context(), path); err == nil {
		t.Error("an existing file was overwritten")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("keepMe")) || bytes.Contains(data, []byte("SQLite format 3")) {
		t.Error("the backup is not encrypted")
	}
	restored := openAt(t, path, key)
	results, err := restored.Search(t.Context(), Query{Text: "keep", Vector: []float32{1, 0}})
	if err != nil || len(results) != 1 {
		t.Errorf("search in the backup: %v, error %v", results, err)
	}
	if head, err := restored.VerifyAudit(t.Context()); err != nil || head.Entries != 1 {
		t.Errorf("audit in the backup: %v, error %v", head, err)
	}
	if s, err := Open(t.Context(), path, newKey(t)); err == nil {
		s.Close()
		t.Error("the backup opened with another key")
	}
}

func TestAuditDetectsChanges(t *testing.T) {
	const unlock = `DROP TRIGGER audit_no_update; DROP TRIGGER audit_no_delete;`
	for _, tt := range []struct {
		name, attack string
	}{
		{"changed", unlock + `UPDATE audit SET actor = 'someone else' WHERE id = 2`},
		{"text moved between fields", unlock + `UPDATE audit SET actor = 'agentsea', action = 'rch' WHERE id = 2`},
		{"removed from the middle", unlock + `DELETE FROM audit WHERE id = 2`},
		{"removed from the end", unlock + `DELETE FROM audit WHERE id = 3`},
		{"all removed", unlock + `DELETE FROM audit`},
		{"reordered", unlock + `UPDATE audit SET id = 9 WHERE id = 1; UPDATE audit SET id = 1 WHERE id = 2; UPDATE audit SET id = 2 WHERE id = 9`},
		{"added", `INSERT INTO audit SELECT 4, at, actor, action, request, decision, nodes, tokens, hash, hash FROM audit WHERE id = 3`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			for range 3 {
				if err := s.AppendAudit(t.Context(), AuditEntry{Actor: "agent", Action: "search", Decision: "allow"}); err != nil {
					t.Fatal(err)
				}
			}
			if head, err := s.VerifyAudit(t.Context()); err != nil || head.Entries != 3 {
				t.Fatalf("before: %v, error %v", head, err)
			}
			if _, err := s.writer.ExecContext(t.Context(), tt.attack); err != nil {
				t.Fatal(err)
			}
			if _, err := s.VerifyAudit(t.Context()); !errors.Is(err, ErrAudit) {
				t.Errorf("error = %v, want ErrAudit", err)
			}
		})
	}
}

func TestAuditEntriesAreReadOnly(t *testing.T) {
	s := newStore(t)
	if head, err := s.VerifyAudit(t.Context()); err != nil || head.Entries != 0 {
		t.Errorf("empty log: %v, error %v", head, err)
	}
	if err := s.AppendAudit(t.Context(), AuditEntry{Actor: "agent"}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`UPDATE audit SET actor = 'x'`, `DELETE FROM audit`} {
		if _, err := s.writer.ExecContext(t.Context(), query); err == nil {
			t.Errorf("%s succeeded", query)
		}
	}
	if _, err := s.reader.ExecContext(t.Context(), `DELETE FROM nodes`); err == nil {
		t.Error("the read connection can write")
	}
}

func TestConcurrentUse(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "graph.db"), newKey(t)
	// Two stores on one file behave like two kadi processes.
	stores := []*Store{openAt(t, path, key), openAt(t, path, key)}
	var wg sync.WaitGroup
	for i := range 8 {
		s := stores[i%2]
		wg.Go(func() {
			for j := range 10 {
				name := fmt.Sprintf("f%d", i)
				if err := s.ReplaceFiles(t.Context(), file(name, []string{name}, call(name, "f0", j))); err != nil {
					t.Error(err)
				}
				if _, _, err := s.Flow(t.Context(), name, 3, 10); err != nil {
					t.Error(err)
				}
				if err := s.AppendAudit(t.Context(), AuditEntry{Actor: name}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if head, err := stores[0].VerifyAudit(t.Context()); err != nil || head.Entries != 80 {
		t.Errorf("audit: %v, error %v", head, err)
	}
	if got := count(t, stores[0], `SELECT count(*) FROM nodes`); got != 8 {
		t.Errorf("%d nodes, want 8", got)
	}
}

func TestDataSourceKeepsKeyAsHex(t *testing.T) {
	key := bytes.Repeat([]byte(`"';`), KeySize)[:KeySize]
	_, query, _ := bytes.Cut([]byte(dataSource("a?b.db", key, url.Values{})), []byte("?"))
	values, err := url.ParseQuery(string(query))
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, "key", values.Get("_pragma_key"), fmt.Sprintf("x'%x'", key))
	openAt(t, filepath.Join(t.TempDir(), "graph.db"), key)
}

func TestSplitWords(t *testing.T) {
	for name, want := range map[string]string{
		"parseHTTPRequest": "parse HTTP Request",
		"userID":           "user ID",
		"Login":            "Login",
		"snake_case":       "snake_case",
		"größeÄndern":      "größe Ändern",
		"":                 "",
	} {
		wantEqual(t, name, SplitWords(name), want)
	}
}

var (
	verbs = []string{"create", "update", "delete", "find", "parse", "send", "check", "load", "render", "merge"}
	nouns = []string{"User", "Order", "Invoice", "Session", "Report", "Ticket", "Product", "Payment", "Address", "Message",
		"Token", "Policy", "Backup", "Project", "Comment", "Branch", "Commit", "Review", "Setting", "Account"}
)

func functionName(i int) string {
	return fmt.Sprintf("%s%s%d", verbs[i%10], nouns[i/10%20], i)
}

// largeGraph has 10,000 nodes in 500 files, and 25,000 edges.
func largeGraph() []FileGraph {
	const files, perFile, total = 500, 20, 10_000
	graphs := make([]FileGraph, files)
	for f := range graphs {
		names := make([]string, perFile)
		for i := range names {
			names[i] = functionName(f*perFile + i)
		}
		g := file(fmt.Sprintf("pkg/file%d.go", f), names)
		for e := range 50 {
			from := f*perFile + e%perFile
			g.Edges = append(g.Edges, call(functionName(from), functionName((from*7+e*13+1)%total), e))
		}
		graphs[f] = g
	}
	return graphs
}

func BenchmarkReplaceLargeGraph(b *testing.B) {
	graphs := largeGraph()
	for b.Loop() {
		b.StopTimer()
		s := newStore(b)
		b.StartTimer()
		replace(b, s, graphs...)
	}
}

func BenchmarkLargeGraph(b *testing.B) {
	s := newStore(b)
	graphs := largeGraph()
	replace(b, s, graphs...)
	vectors := map[string][]float32{}
	for i := range 10_000 {
		v := make([]float32, 384)
		v[i%384], v[(i*7)%384] = 1, 0.5
		vectors[functionName(i)] = v
	}
	if err := s.SetVectors(b.Context(), "m", vectors); err != nil {
		b.Fatal(err)
	}
	for _, bench := range []struct {
		name string
		run  func() error
	}{
		{"ReplaceOneFile", func() error { return s.ReplaceFiles(b.Context(), graphs[3]) }},
		{"SearchText", func() error {
			_, err := s.Search(b.Context(), Query{Text: "update invoice"})
			return err
		}},
		{"SearchTextAndVector", func() error {
			_, err := s.Search(b.Context(), Query{Text: "update invoice", Vector: vectors[functionName(42)]})
			return err
		}},
		{"Flow", func() error { _, _, err := s.Flow(b.Context(), functionName(1), 6, 200); return err }},
		{"ReachCallers", func() error { _, _, err := s.Reach(b.Context(), functionName(1), In, 3, 500, Calls); return err }},
	} {
		b.Run(bench.name, func(b *testing.B) {
			for b.Loop() {
				if err := bench.run(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
