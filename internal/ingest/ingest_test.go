package ingest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/parser/code"
	"github.com/dhruvsoni-2001/kadi/internal/parser/web"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	name = filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "graph.db"), bytes.Repeat([]byte{7}, store.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func index(t *testing.T, s *store.Store, root string) Result {
	t.Helper()
	r, err := Run(t.Context(), s, nil, root, "r")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// target returns what the first call made by key leads to.
func target(t *testing.T, s *store.Store, key string) (string, bool) {
	t.Helper()
	steps, _, err := s.Flow(t.Context(), key, 1, 10)
	if err != nil || len(steps) == 0 {
		t.Fatalf("flow: %d steps, error %v", len(steps), err)
	}
	return steps[0].Call.Target, steps[0].Node != nil
}

func TestMinifiedCodeIsOnlyListed(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	write(t, root, "lib.min.js", "function a(){}function b(){}")
	if r := index(t, s, root); r.Files != 1 || r.Nodes != 1 || r.Functions != 0 {
		t.Errorf("%+v", r)
	}
}

func TestOnlyChangesAreWritten(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	write(t, root, "go.mod", "module example.com/a\n")
	write(t, root, "main.go", "package main\nfunc main() { helper() }\n")
	write(t, root, "other.go", "package main\nfunc other() {}\n")
	write(t, root, "notes.md", "# Notes")
	if r := index(t, s, root); r.Files != 4 || r.Parsed != 2 || r.Written != 4 || r.Linked != 0 {
		t.Errorf("first run: %+v", r)
	}
	if r := index(t, s, root); r.Written != 0 || r.Deleted != 0 {
		t.Errorf("second run without changes: %+v", r)
	}

	// A new file gives main.go's call a target, so both are written.
	write(t, root, "helper.go", "package main\nfunc helper() {}\n")
	if r := index(t, s, root); r.Written != 2 || r.Linked != 1 {
		t.Errorf("after adding a file: %+v", r)
	}
	if key, found := target(t, s, "r:main.go#main"); key != "r:helper.go#helper" || !found {
		t.Errorf("main calls %s, found %v", key, found)
	}

	if err := os.Remove(filepath.Join(root, "helper.go")); err != nil {
		t.Fatal(err)
	}
	if r := index(t, s, root); r.Written != 1 || r.Deleted != 1 {
		t.Errorf("after deleting a file: %+v", r)
	}
	if found, err := s.Search(t.Context(), store.Query{Text: "helper"}); err != nil || len(found) != 0 {
		t.Errorf("the deleted function is still found: %v, %v", found, err)
	}
}

func TestSecretsNeverReachTheStore(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	secret := "hunter2" + "hunter2"
	token := "ghp" + "_" + "a1B2c3D4a1B2c3D4a1B2c3D4a1B2c3D4a1B2"
	write(t, root, "a.py", "def login(user, password=\""+secret+"\"):\n    \"\"\"Use "+token+" or mail asha@kadi-test.io.\"\"\"\n    if user == \"x\" and password == \""+secret+"\": go()\n")
	write(t, root, "a.ts", "// token: "+token+"\nexport const api = (token = \""+secret+"\") => { if (token === '"+secret+"') go() }\n")
	write(t, root, ".env", "PASSWORD="+secret)
	if r := index(t, s, root); r.Redacted < 6 {
		t.Errorf("only %d values were removed", r.Redacted)
	}
	// Read back everything, including conditions on calls.
	found := 0
	for _, name := range []string{"login", "api"} {
		nodes, err := s.Named(t.Context(), name)
		if err != nil || len(nodes) != 1 {
			t.Fatalf("%s: %v, %v", name, nodes, err)
		}
		steps, _, err := s.Flow(t.Context(), nodes[0].Key, 1, 10)
		if err != nil || len(steps) != 1 {
			t.Fatalf("flow of %s: %v, %v", name, steps, err)
		}
		n := nodes[0]
		for _, text := range []string{n.Signature, n.Doc, steps[0].Call.Condition} {
			if bytes.Contains([]byte(text), []byte("REDACTED")) {
				found++
			}
			for _, private := range []string{secret, token, "asha@"} {
				if bytes.Contains([]byte(text), []byte(private)) {
					t.Errorf("%q is stored in %q", private, text)
				}
			}
		}
	}
	if found < 5 {
		t.Errorf("only %d of the stored texts show a redaction, so the test proves little", found)
	}
}

func TestGitIgnoreIsFollowed(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	write(t, root, "a.go", "package a")
	write(t, root, "made/b.go", "package b")
	write(t, root, "node_modules/c.js", "c()")
	// Without Git, only well-known folders are left out.
	if r := index(t, s, root); r.Files != 2 {
		t.Errorf("without git: %+v", r)
	}
	if out, err := exec.Command("git", "-C", root, "init").CombinedOutput(); err != nil {
		t.Skipf("git: %v %s", err, out)
	}
	write(t, root, ".gitignore", "made/\nnode_modules/\n")
	if r := index(t, s, root); r.Files != 2 || r.Deleted != 1 { // .gitignore and a.go
		t.Errorf("with git: %+v", r)
	}
}

func TestUnsuitableFilesAreSkipped(t *testing.T) {
	root, s, outside := t.TempDir(), newStore(t), t.TempDir()
	write(t, root, "ok.py", "def ok(): pass")
	write(t, root, "binary.py", "a\x00b")
	write(t, root, "latin.py", "# caf\xe9")
	write(t, root, "large.py", string(bytes.Repeat([]byte("# x\n"), maxFileSize/4+1)))
	write(t, outside, "private.py", "def private(): pass")
	want := 3
	if err := os.Symlink(filepath.Join(outside, "private.py"), filepath.Join(root, "link.py")); err == nil {
		want++
	} else {
		t.Logf("links are not tested: %v", err) // Windows needs a permission for them
	}
	if r := index(t, s, root); r.Parsed != 1 || r.Skipped != want {
		t.Errorf("%+v, want %d skipped", r, want)
	}
}

// A web page is linked to the files it loads and the pages it links to, but
// only to those in the folder.
func TestWebPagesAreLinked(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	write(t, root, "index.html", `<link rel="stylesheet" href="site.css">
<script src="app.js"></script>
<script src="missing.js"></script>
<a href="about.html">About</a>`)
	write(t, root, "site.css", `@import "base.css";`)
	write(t, root, "base.css", "body {}\n")
	write(t, root, "app.js", "function start() {}\n")
	write(t, root, "about.html", "<p>About</p>\n")
	write(t, root, "notes.txt", "one\ntwo\nthree\n")
	r := index(t, s, root)
	if r.Web != 4 || r.Parsed != 1 || r.Files != 6 {
		t.Errorf("%+v", r)
	}
	order, err := s.LoadOrder(t.Context(), "r:index.html", 10)
	if err != nil {
		t.Fatal(err)
	}
	var loaded []string
	for _, l := range order {
		loaded = append(loaded, l.Node.Path)
	}
	if got := strings.Join(loaded, " "); got != "base.css site.css app.js index.html" {
		t.Errorf("load order %q", got)
	}
	reached, _, err := s.Reach(t.Context(), "r:index.html", store.Out, 1, 10, web.Links)
	if err != nil || len(reached) != 1 || reached[0].Node.Path != "about.html" {
		t.Errorf("links %+v, %v", reached, err)
	}
	// A file kadi can't read keeps its number of lines.
	if n, err := s.Node(t.Context(), "r:notes.txt"); err != nil || n.StartLine != 1 || n.EndLine != 3 {
		t.Errorf("notes.txt %+v, %v", n, err)
	}
	if again := index(t, s, root); again.Written != 0 {
		t.Errorf("nothing changed, but %d files were written", again.Written)
	}
}

func TestRequestsReachTheDatabase(t *testing.T) {
	root, s := t.TempDir(), newStore(t)
	write(t, root, "web/form.ts", `export async function save() {
  await fetch("/api/notes", { method: "POST" });
}
`)
	write(t, root, "api/notes.controller.ts", `@Controller('api/notes')
export class NotesController {
  constructor(private prisma: PrismaService) {}

  @Post()
  create() {
    return this.prisma.note.create({ data: {} });
  }
}
`)
	write(t, root, "api/prisma.service.ts", "import { PrismaClient } from '@prisma/client';\nexport class PrismaService extends PrismaClient {}\n")
	write(t, root, "prisma/schema.prisma", "datasource db {\n  provider = \"sqlite\"\n  url = env(\"DATABASE_URL\")\n}\nmodel Note {\n  id Int @id\n}\n")
	index(t, s, root)
	path, err := s.Path(t.Context(), "r:web/form.ts#save", "r:prisma/schema.prisma#db", 6, store.Calls, code.StoredIn)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range path {
		names = append(names, n.Kind+" "+n.Name)
	}
	if got, want := strings.Join(names, " > "), "function save > route POST /api/notes > method create > table Note > database db"; got != want {
		t.Errorf("path\n got %s\nwant %s", got, want)
	}
}
