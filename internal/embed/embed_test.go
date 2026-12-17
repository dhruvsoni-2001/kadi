package embed

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The vocabulary of the test model. Each row of its table is the row's number
// in binary, as -1 and 1, so every vector can be worked out by hand.
var vocabulary = []string{"[UNK]", "log", "##in", "sign", "in", "user", "_", "cafe", "漢", "(", "##s", "ss"}

func tokenizerJSON(change func(map[string]any)) []byte {
	vocab := map[string]int{}
	for i, piece := range vocabulary {
		vocab[piece] = i
	}
	file := map[string]any{
		"added_tokens":  []any{map[string]any{"content": "[UNK]", "special": true}},
		"normalizer":    map[string]any{"type": "BertNormalizer", "clean_text": true, "handle_chinese_chars": true, "strip_accents": nil, "lowercase": true},
		"pre_tokenizer": map[string]any{"type": "BertPreTokenizer"},
		"model": map[string]any{"type": "WordPiece", "unk_token": "[UNK]", "continuing_subword_prefix": "##",
			"max_input_chars_per_word": 10, "vocab": vocab},
	}
	if change != nil {
		change(file)
	}
	data, err := json.Marshal(file)
	if err != nil {
		panic(err)
	}
	return data
}

func tensor(header string, numbers []byte) []byte {
	data := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	return append(append(data, header...), numbers...)
}

func table() []byte {
	var numbers []byte
	for row := range vocabulary {
		for bit := range 4 {
			numbers = append(numbers, byte(int8(row>>bit&1*2-1)))
		}
	}
	return tensor(fmt.Sprintf(`{"embeddings":{"dtype":"I8","shape":[%d,4],"data_offsets":[0,%d]}}`, len(vocabulary), len(numbers)), numbers)
}

func save(t *testing.T, table, tokenizer []byte) string {
	t.Helper()
	folder := t.TempDir()
	for name, data := range map[string][]byte{TableFile: table, TokenizerFile: tokenizer} {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func TestTokens(t *testing.T) {
	m, err := Load(save(t, table(), tokenizerJSON(nil)))
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string][]string{
		"login":                 {"log", "##in"},
		"LogIn  user_in(":       {"log", "##in", "user", "_", "in", "("},
		"Café漢log":              {"cafe", "漢", "log"},
		"sign\u200bin":          {"sign", "##in"},
		"user unknown logx":     {"user"},
		"log\fin\tin":           {"log", "##in", "in"},
		"users ẞ":               {"user", "##s"},
		strings.Repeat("in", 9): nil, // longer than a word may be
		"":                      nil,
	} {
		var got []string
		for _, id := range m.tokenizer.tokens(text) {
			got = append(got, vocabulary[id])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestEncode(t *testing.T) {
	m, err := Load(save(t, table(), tokenizerJSON(nil)))
	if err != nil {
		t.Fatal(err)
	}
	// sign is row 3 (1, 1, -1, -1) and user is row 5 (1, -1, 1, -1).
	half := float32(math.Sqrt(0.5))
	if got, want := m.Encode("Sign user"), []float32{half, 0, 0, -half}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := m.Encode("nothing known"); got != nil {
		t.Errorf("a vector for unknown text: %v", got)
	}
	if m.Size() != 4 || m.Name() == "" {
		t.Errorf("size %d, name %q", m.Size(), m.Name())
	}
}

func TestNumberTypes(t *testing.T) {
	want := []float32{1, -2, 0.5, 65504}
	var half, full []byte
	for _, h := range []uint16{0x3c00, 0xc000, 0x3800, 0x7bff} {
		half = binary.LittleEndian.AppendUint16(half, h)
	}
	for _, x := range want {
		full = binary.LittleEndian.AppendUint32(full, math.Float32bits(x))
	}
	for name, data := range map[string][]byte{
		"F16": tensor(`{"__metadata__":{"a":"b"},"embeddings":{"dtype":"F16","shape":[2,2],"data_offsets":[0,8]}}`, half),
		"F32": tensor(`{"embeddings":{"dtype":"F32","shape":[2,2],"data_offsets":[0,16]}}`, full),
	} {
		got, rows, size, err := parseTable(data)
		if err != nil || rows != 2 || size != 2 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, %d rows, size %d, error %v", name, got, rows, size, err)
		}
	}
	if got := halfFloat(1); got != float32(math.Ldexp(1, -24)) {
		t.Errorf("smallest half float = %v", got)
	}
}

func TestUnsuitableModelsAreRefused(t *testing.T) {
	good, words := table(), tokenizerJSON(nil)
	set := func(part, key string, value any) []byte {
		return tokenizerJSON(func(f map[string]any) { f[part].(map[string]any)[key] = value })
	}
	for name, m := range map[string][2][]byte{
		"empty table":       {nil, words},
		"cut header":        {good[:20], words},
		"cut numbers":       {good[:len(good)-1], words},
		"other tensors":     {tensor(`{"embeddings":{},"weights":{}}`, nil), words},
		"other numbers":     {tensor(`{"embeddings":{"dtype":"I64","shape":[1,1],"data_offsets":[0,8]}}`, make([]byte, 8)), words},
		"huge shape":        {tensor(`{"embeddings":{"dtype":"I8","shape":[4611686018427387904,4],"data_offsets":[0,0]}}`, nil), words},
		"not a number":      {tensor(`{"embeddings":{"dtype":"F16","shape":[1,1],"data_offsets":[0,2]}}`, []byte{0, 0x7c}), words},
		"not JSON":          {good, []byte("x")},
		"other tokenizer":   {good, set("model", "type", "BPE")},
		"other normalizer":  {good, set("normalizer", "type", "NFC")},
		"other splitter":    {good, set("pre_tokenizer", "type", "Metaspace")},
		"piece out of rows": {good, set("model", "vocab", map[string]int{"a": len(vocabulary)})},
		"no pieces":         {good, set("model", "vocab", map[string]int{})},
		"added words":       {good, tokenizerJSON(func(f map[string]any) { f["added_tokens"] = []any{map[string]any{"content": "x"}} })},
	} {
		if _, err := Load(save(t, m[0], m[1])); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Load(t.TempDir()); err == nil {
		t.Error("an empty folder was accepted")
	}
}

func FuzzEncode(f *testing.F) {
	t, err := parseTokenizer(tokenizerJSON(nil), len(vocabulary))
	if err != nil {
		f.Fatal(err)
	}
	f.Add("LogIn café 漢 \xff\x00")
	f.Fuzz(func(_ *testing.T, text string) { t.tokens(text) })
}

func BenchmarkEncode(b *testing.B) {
	tokenizer, err := parseTokenizer(tokenizerJSON(nil), len(vocabulary))
	if err != nil {
		b.Fatal(err)
	}
	m := &Model{size: 256, table: make([]float32, 256*len(vocabulary)), tokenizer: tokenizer}
	m.table[256] = 1
	text := strings.Repeat("func login(user) { signin(users) }\n", 60)
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		m.Encode(text)
	}
}
