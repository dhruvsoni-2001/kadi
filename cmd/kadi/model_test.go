package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/embed"
	"github.com/dhruvsoni-2001/kadi/internal/security/netguard"
)

// smallModel returns the files of a model that knows a few words. Words in the
// same group have the same vector.
func smallModel(t *testing.T, groups ...string) map[string][]byte {
	t.Helper()
	vocab := map[string]int{"[UNK]": 0}
	table := make([]byte, len(groups))
	for i, group := range groups {
		for _, word := range strings.Fields(group) {
			vocab[word] = len(vocab)
			row := make([]byte, len(groups))
			row[i] = 100
			table = append(table, row...)
		}
	}
	header, err := json.Marshal(map[string]any{"embeddings": map[string]any{
		"dtype": "I8", "shape": []int{len(vocab), len(groups)}, "data_offsets": []int{0, len(table)}}})
	if err != nil {
		t.Fatal(err)
	}
	tokenizer, err := json.Marshal(map[string]any{
		"normalizer":    map[string]any{"type": "BertNormalizer", "clean_text": true, "lowercase": true},
		"pre_tokenizer": map[string]any{"type": "BertPreTokenizer"},
		"model":         map[string]any{"type": "WordPiece", "unk_token": "[UNK]", "continuing_subword_prefix": "##", "vocab": vocab},
	})
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		embed.TableFile:     append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(header))), header...), table...),
		embed.TokenizerFile: tokenizer,
	}
}

func privateFolders(t *testing.T) {
	t.Helper()
	t.Setenv("KADI_KEY", strings.Repeat("ab", 32))
	for _, name := range []string{"LocalAppData", "XDG_CACHE_HOME", "HOME"} {
		t.Setenv(name, t.TempDir())
	}
}

func writeFiles(t *testing.T, folder string, files map[string][]byte) {
	t.Helper()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchByMeaning(t *testing.T) {
	privateFolders(t)
	folder, model := t.TempDir(), t.TempDir()
	writeFiles(t, folder, map[string][]byte{"main.go": []byte("package main\n\nfunc verifyPassword() {}\n\nfunc drawChart() {}\n")})
	command := func(want int, args ...string) string {
		t.Helper()
		code, stdout, stderr := runCommand(args...)
		if code != want {
			t.Fatalf("%v: code %d, want %d:\n%s%s", args, code, want, stdout, stderr)
		}
		return stdout + stderr
	}
	if out := command(0, "index", folder); !strings.Contains(out, "kadi model install") {
		t.Errorf("no word about the missing model:\n%s", out)
	}
	command(1, "search", "-C", folder, "credentials")

	writeFiles(t, model, smallModel(t, "credentials password", "chart plot"))
	command(0, "model", "add", model)
	if out := command(0, "index", folder); !strings.Contains(out, "2 vectors made") || !strings.Contains(out, "0 files written") {
		t.Errorf("a new model must give vectors to unchanged files:\n%s", out)
	}
	if out := command(0, "index", folder); !strings.Contains(out, "0 vectors made") {
		t.Errorf("vectors were made twice:\n%s", out)
	}
	for question, want := range map[string]string{"credentials": "verifyPassword", "plot": "drawChart"} {
		if out := command(0, "search", "-C", folder, question); !strings.HasPrefix(out, "function  "+want) {
			t.Errorf("%s: want %s first:\n%s", question, want, out)
		}
	}

	// Vectors of the old model must not be compared with those of a new one.
	writeFiles(t, model, smallModel(t, "chart credentials", "password plot"))
	command(0, "model", "add", model)
	command(1, "search", "-C", folder, "credentials")
	command(0, "index", folder)
	if out := command(0, "search", "-C", folder, "credentials"); !strings.HasPrefix(out, "function  drawChart") {
		t.Errorf("the new model is not used:\n%s", out)
	}

	// A bad model must not replace a good one.
	writeFiles(t, model, map[string][]byte{embed.TableFile: []byte("broken")})
	command(1, "model", "add", model)
	command(0, "search", "-C", folder, "credentials")
}

func TestFetchModel(t *testing.T) {
	privateFolders(t)
	files := smallModel(t, "a b", "c")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch data, ok := files[strings.TrimPrefix(r.URL.Path, "/")]; {
		case r.URL.Path == "/away/"+embed.TableFile:
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		case ok:
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	source := func(address string) download {
		d := download{address: address}
		for _, name := range []string{embed.TableFile, embed.TokenizerFile} {
			d.files = append(d.files, remoteFile{name, int64(len(files[name])), sha256Sum(files[name])})
		}
		return d
	}
	changed := source(server.URL + "/")
	changed.files[1].checksum = sha256Sum(nil)
	longer := source(server.URL + "/")
	longer.files[0].size--
	for name, d := range map[string]download{"changed": changed, "longer": longer, "missing": source(server.URL + "/no/")} {
		if err := fetchModel(t.Context(), d); err == nil {
			t.Errorf("%s: installed", name)
		}
	}
	if err := fetchModel(t.Context(), source(server.URL+"/away/")); !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("a redirect to another host: %v", err)
	}
	if m, err := loadModel(); m != nil || err != nil {
		t.Errorf("a failed download left a model: %v, error %v", m, err)
	}
	if err := fetchModel(t.Context(), source(server.URL+"/")); err != nil {
		t.Fatal(err)
	}
	if m, err := loadModel(); err != nil || m == nil || m.Size() != 2 {
		t.Errorf("model %v, error %v", m, err)
	}
}
