package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// tokenizer splits text into the word pieces of a model, the way BERT does:
// clean the text, split it at spaces and punctuation, then take the longest
// known piece again and again. It gives up on any other kind of tokenizer,
// because wrong pieces would give wrong vectors without any sign of it.
type tokenizer struct {
	pieces    map[string]int
	prefix    string // of a piece that continues a word
	unknown   int
	maxWord   int // longer words are unknown
	longest   int // bytes in the longest piece
	lower     bool
	noAccents bool
	clean     bool
	splitHan  bool
}

func parseTokenizer(data []byte, rows int) (*tokenizer, error) {
	var file struct {
		Added []struct {
			Content string `json:"content"`
			Special bool   `json:"special"`
		} `json:"added_tokens"`
		Normalizer *struct {
			Type         string `json:"type"`
			CleanText    bool   `json:"clean_text"`
			ChineseChars bool   `json:"handle_chinese_chars"`
			StripAccents *bool  `json:"strip_accents"`
			Lowercase    bool   `json:"lowercase"`
		} `json:"normalizer"`
		PreTokenizer *struct {
			Type string `json:"type"`
		} `json:"pre_tokenizer"`
		Model struct {
			Type    string         `json:"type"`
			Unknown string         `json:"unk_token"`
			Prefix  string         `json:"continuing_subword_prefix"`
			MaxWord int            `json:"max_input_chars_per_word"`
			Vocab   map[string]int `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Model.Type != "WordPiece" {
		return nil, fmt.Errorf("unsupported tokenizer %q", file.Model.Type)
	}
	if file.Normalizer == nil || file.Normalizer.Type != "BertNormalizer" {
		return nil, errors.New("unsupported normalizer")
	}
	if file.PreTokenizer == nil || file.PreTokenizer.Type != "BertPreTokenizer" {
		return nil, errors.New("unsupported pre-tokenizer")
	}
	for _, a := range file.Added {
		if !a.Special {
			return nil, fmt.Errorf("unsupported added token %q", a.Content)
		}
	}
	t := &tokenizer{
		pieces: file.Model.Vocab, prefix: file.Model.Prefix, maxWord: file.Model.MaxWord, unknown: -1,
		lower: file.Normalizer.Lowercase, clean: file.Normalizer.CleanText, splitHan: file.Normalizer.ChineseChars,
	}
	t.noAccents = t.lower
	if file.Normalizer.StripAccents != nil {
		t.noAccents = *file.Normalizer.StripAccents
	}
	if t.maxWord <= 0 {
		t.maxWord = 100
	}
	if id, ok := t.pieces[file.Model.Unknown]; ok {
		t.unknown = id
	}
	for piece, id := range t.pieces {
		if id < 0 || id >= rows {
			return nil, fmt.Errorf("piece %q has number %d, but the table has %d rows", piece, id, rows)
		}
		t.longest = max(t.longest, len(piece))
	}
	if len(t.pieces) == 0 {
		return nil, errors.New("there are no pieces")
	}
	return t, nil
}

// tokens returns the table rows for text, without unknown words.
func (t *tokenizer) tokens(text string) []int {
	var ids []int
	for _, word := range t.words(text) {
		start := len(ids)
		for rest, prefix := word, ""; rest != ""; prefix = t.prefix {
			id, size := t.longestPiece(prefix, rest)
			if size == 0 {
				ids = ids[:start] // one unknown part makes the whole word unknown
				break
			}
			if id != t.unknown {
				ids = append(ids, id)
			}
			rest = rest[size:]
		}
	}
	return ids
}

func (t *tokenizer) longestPiece(prefix, word string) (id, size int) {
	for end := min(len(word), t.longest); end > 0; end-- {
		if id, ok := t.pieces[prefix+word[:end]]; ok {
			return id, end
		}
	}
	return 0, 0
}

// words cleans text and splits it at spaces and around punctuation.
func (t *tokenizer) words(text string) []string {
	if t.noAccents {
		text = norm.NFD.String(text)
	}
	var words []string
	var word strings.Builder
	length := 0
	flush := func() {
		if length > 0 && length <= t.maxWord {
			words = append(words, word.String())
		}
		word.Reset()
		length = 0
	}
	for _, r := range text {
		switch {
		case t.noAccents && unicode.Is(unicode.Mn, r):
		case r == '\t', r == '\n', r == '\r':
			flush()
		// This comes before spaces: BERT drops a form feed, it doesn't split there.
		case t.clean && (r == unicode.ReplacementChar || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co)):
		case unicode.IsSpace(r):
			flush()
		case isPunctuation(r), t.splitHan && isHan(r):
			flush()
			words = append(words, string(r))
		case t.lower:
			lower := strings.ToLower(string(r)) // one letter can become two
			word.WriteString(lower)
			length += len([]rune(lower))
		default:
			word.WriteRune(r)
			length++
		}
	}
	flush()
	return words
}

// isPunctuation counts every ASCII symbol, as BERT does.
func isPunctuation(r rune) bool {
	return r >= '!' && r <= '/' || r >= ':' && r <= '@' || r >= '[' && r <= '`' || r >= '{' && r <= '~' || unicode.IsPunct(r)
}

func isHan(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF || r >= 0x3400 && r <= 0x4DBF || r >= 0x20000 && r <= 0x2CEAF ||
		r >= 0xF900 && r <= 0xFAFF || r >= 0x2F800 && r <= 0x2FA1F
}
