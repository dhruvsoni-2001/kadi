// Package embed turns text into vectors, so that texts with a similar meaning
// can be found. It uses a static model: a table with one vector for each word
// piece, and the average of those in a text. That needs no graphics card, no
// other program and no network.
//
// It reads models in the Model2Vec format.
package embed

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// Files that make up a model.
const (
	TableFile     = "model.safetensors"
	TokenizerFile = "tokenizer.json"
)

const (
	maxFileSize   = 1 << 30
	maxDimensions = 4096
)

// Model turns text into vectors. It is safe for concurrent use.
type Model struct {
	name      string
	size      int
	table     []float32
	tokenizer *tokenizer
}

// Load reads the model in folder.
func Load(folder string) (*Model, error) {
	m, err := load(folder)
	if err != nil {
		return nil, fmt.Errorf("load model from %s: %w", folder, err)
	}
	return m, nil
}

func load(folder string) (*Model, error) {
	table, err := read(filepath.Join(folder, TableFile))
	if err != nil {
		return nil, err
	}
	words, err := read(filepath.Join(folder, TokenizerFile))
	if err != nil {
		return nil, err
	}
	m := &Model{}
	var wait sync.WaitGroup
	defer wait.Wait()
	wait.Go(func() {
		h := sha256.New()
		h.Write(table)
		h.Write(words)
		m.name = "static-" + hex.EncodeToString(h.Sum(nil)[:8])
	})
	var rows int
	if m.table, rows, m.size, err = parseTable(table); err != nil {
		return nil, fmt.Errorf("%s: %w", TableFile, err)
	}
	if m.tokenizer, err = parseTokenizer(words, rows); err != nil {
		return nil, fmt.Errorf("%s: %w", TokenizerFile, err)
	}
	return m, nil
}

func read(name string) ([]byte, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, fmt.Errorf("%s is not a file of a suitable size", name)
	}
	return os.ReadFile(name)
}

// Name identifies the model by its content. Vectors from models with different
// names can't be compared.
func (m *Model) Name() string { return m.name }

// Size is the length of every vector.
func (m *Model) Size() int { return m.size }

// Encode returns the vector for text, with length 1. It returns nil if the model
// knows nothing in the text.
func (m *Model) Encode(text string) []float32 {
	sum := make([]float64, m.size)
	for _, id := range m.tokenizer.tokens(text) {
		for i, x := range m.table[id*m.size : (id+1)*m.size] {
			sum[i] += float64(x)
		}
	}
	length := 0.0
	for _, x := range sum {
		length += x * x
	}
	if length == 0 {
		return nil
	}
	length = math.Sqrt(length)
	vector := make([]float32, m.size)
	for i, x := range sum {
		vector[i] = float32(x / length)
	}
	return vector
}

// parseTable reads the only tensor of a safetensors file: a length, a JSON
// header of that length, then the numbers.
func parseTable(data []byte) (table []float32, rows, size int, err error) {
	if len(data) < 8 {
		return nil, 0, 0, errors.New("the file is too short")
	}
	length := binary.LittleEndian.Uint64(data)
	data = data[8:]
	if length > uint64(len(data)) {
		return nil, 0, 0, errors.New("the header is cut off")
	}
	var header map[string]json.RawMessage
	if err := json.Unmarshal(data[:length], &header); err != nil {
		return nil, 0, 0, fmt.Errorf("header: %w", err)
	}
	delete(header, "__metadata__")
	var tensor struct {
		Type    string `json:"dtype"`
		Shape   []int  `json:"shape"`
		Offsets []int  `json:"data_offsets"`
	}
	raw, ok := header["embeddings"]
	if !ok || len(header) != 1 {
		return nil, 0, 0, errors.New("unsupported model: want only a tensor named embeddings")
	}
	if err := json.Unmarshal(raw, &tensor); err != nil {
		return nil, 0, 0, fmt.Errorf("header: %w", err)
	}
	width := map[string]int{"I8": 1, "F16": 2, "F32": 4}[tensor.Type]
	if width == 0 {
		return nil, 0, 0, fmt.Errorf("unsupported number type %q", tensor.Type)
	}
	if len(tensor.Shape) != 2 || len(tensor.Offsets) != 2 || tensor.Offsets[0] != 0 {
		return nil, 0, 0, errors.New("unsupported layout")
	}
	rows, size = tensor.Shape[0], tensor.Shape[1]
	data = data[length:]
	if rows <= 0 || rows > maxFileSize || size <= 0 || size > maxDimensions ||
		rows*size*width != len(data) || tensor.Offsets[1] != len(data) {
		return nil, 0, 0, errors.New("the numbers don't fill the table")
	}
	table = make([]float32, rows*size)
	for i := range table {
		switch width {
		case 1:
			table[i] = float32(int8(data[i]))
		case 2:
			table[i] = halfFloat(binary.LittleEndian.Uint16(data[2*i:]))
		case 4:
			table[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[4*i:]))
		}
		if x := float64(table[i]); math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, 0, 0, errors.New("the table has a value that is not a number")
		}
	}
	return table, rows, size, nil
}

// halfFloat converts a 16-bit floating point number.
func halfFloat(h uint16) float32 {
	sign, exponent, fraction := 1.0, int(h>>10&0x1f), float64(h&0x3ff)
	if h>>15 == 1 {
		sign = -1
	}
	switch exponent {
	case 0:
		return float32(sign * math.Ldexp(fraction, -24))
	case 0x1f:
		return float32(math.NaN()) // also infinity; neither is usable
	}
	return float32(sign * math.Ldexp(1024+fraction, exponent-25))
}
