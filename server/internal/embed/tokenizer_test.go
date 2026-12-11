package embed

import (
	"reflect"
	"testing"
)

// A tiny tokenizer shaped like Gemma's: spaces become ▁, BPE with byte
// fallback, and an end token after the text.
const tinyTokenizer = `{
 "normalizer": {"type": "Replace", "pattern": {"String": " "}, "content": "▁"},
 "pre_tokenizer": null,
 "post_processor": {"type": "TemplateProcessing",
   "single": [{"Sequence": {"id": "A", "type_id": 0}}, {"SpecialToken": {"id": "<eos>", "type_id": 0}}],
   "special_tokens": {"<eos>": {"id": "<eos>", "ids": [1], "tokens": ["<eos>"]}}},
 "model": {"type": "BPE", "byte_fallback": true, "unk_token": "<unk>",
   "vocab": {"<pad>": 0, "<eos>": 1, "<unk>": 2, "r": 3, "e": 4, "d": 5, "▁": 6, "c": 7, "a": 8,
     "re": 9, "red": 10, "▁c": 11, "▁ca": 12, "▁car": 13, "<0x21>": 14},
   "merges": [["r", "e"], ["re", "d"], ["▁", "c"], ["▁c", "a"], ["▁ca", "r"]]}
}`

func TestTokenizer(t *testing.T) {
	tok, err := LoadTokenizer([]byte(tinyTokenizer))
	if err != nil {
		t.Fatal(err)
	}
	if got := tok.Encode("red car!", 8, 0); !reflect.DeepEqual(got, []int64{10, 13, 14, 1, 0, 0, 0, 0}) {
		t.Errorf("red car!: %v", got)
	}
	// Cut to length, keeping the end token.
	if got := tok.Encode("red car red car", 3, 0); !reflect.DeepEqual(got, []int64{10, 13, 1}) {
		t.Errorf("cut: %v", got)
	}
	// Old-style merges written as strings.
	old := `{"model": {"type": "BPE", "vocab": {"a": 0, "b": 1, "ab": 2}, "merges": ["a b"]}}`
	tok, err = LoadTokenizer([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	if got := tok.Encode("abab", 3, 9); !reflect.DeepEqual(got, []int64{2, 2, 9}) {
		t.Errorf("abab: %v", got)
	}
	if _, err := LoadTokenizer([]byte(`{"model": {"type": "WordPiece"}}`)); err == nil {
		t.Error("loaded a WordPiece tokenizer")
	}
}
