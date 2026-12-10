// Package embed turns pictures and words into embeddings with SigLIP 2
// (Apache License 2.0, Google), so footage can be searched in free text
// and taught new things from a few examples.
package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Tokenizer splits text into the model's tokens. It reads the Hugging
// Face tokenizer.json of a byte-pair-encoding (BPE) tokenizer, which is
// what SigLIP 2 uses (Gemma's), and implements the parts of it that
// tokenizer uses: text normalisation, BPE merges with byte fallback, and
// the special tokens added around the text.
type Tokenizer struct {
	vocab       map[string]int64
	ranks       map[[2]string]int
	unk         int64
	byteFall    bool
	replace     [][2]string // normaliser: replace these strings, in order
	prepend     string      // normaliser: put before the text
	lower       bool
	before      []int64 // added before the text's tokens
	after       []int64 // added after
	splitSpaces bool    // pre-tokeniser splits on the space marker
}

type tokJSON struct {
	Normalizer    json.RawMessage `json:"normalizer"`
	PreTokenizer  json.RawMessage `json:"pre_tokenizer"`
	PostProcessor json.RawMessage `json:"post_processor"`
	Model         struct {
		Type         string           `json:"type"`
		Vocab        map[string]int64 `json:"vocab"`
		Merges       json.RawMessage  `json:"merges"`
		UnkToken     *string          `json:"unk_token"`
		ByteFallback bool             `json:"byte_fallback"`
	} `json:"model"`
}

type normJSON struct {
	Type        string     `json:"type"`
	Normalizers []normJSON `json:"normalizers"`
	Pattern     struct {
		String string `json:"String"`
	} `json:"pattern"`
	Content string `json:"content"`
	Prepend string `json:"prepend"`
}

// LoadTokenizer reads a tokenizer.json.
func LoadTokenizer(b []byte) (*Tokenizer, error) {
	var j tokJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	if j.Model.Type != "BPE" {
		return nil, fmt.Errorf("tokenizer: model type %q is not supported", j.Model.Type)
	}
	t := &Tokenizer{vocab: j.Model.Vocab, ranks: map[[2]string]int{}, unk: -1, byteFall: j.Model.ByteFallback}
	if j.Model.UnkToken != nil {
		if id, ok := t.vocab[*j.Model.UnkToken]; ok {
			t.unk = id
		}
	}
	// Merges are "a b" strings in older files and ["a", "b"] pairs in newer.
	var asStrings []string
	var asPairs [][2]string
	if err := json.Unmarshal(j.Model.Merges, &asStrings); err == nil {
		for i, m := range asStrings {
			a, b, ok := strings.Cut(m, " ")
			if !ok {
				return nil, fmt.Errorf("tokenizer: bad merge %q", m)
			}
			t.ranks[[2]string{a, b}] = i
		}
	} else if err := json.Unmarshal(j.Model.Merges, &asPairs); err == nil {
		for i, p := range asPairs {
			t.ranks[p] = i
		}
	} else {
		return nil, errors.New("tokenizer: unreadable merges")
	}
	if len(j.Normalizer) > 0 && string(j.Normalizer) != "null" {
		var n normJSON
		if err := json.Unmarshal(j.Normalizer, &n); err != nil {
			return nil, fmt.Errorf("tokenizer: normalizer: %w", err)
		}
		if err := t.addNorm(n); err != nil {
			return nil, err
		}
	}
	if len(j.PreTokenizer) > 0 && string(j.PreTokenizer) != "null" {
		var p struct {
			Type    string `json:"type"`
			Pattern struct {
				String string `json:"String"`
			} `json:"pattern"`
			Replacement   string            `json:"replacement"`
			PrependScheme string            `json:"prepend_scheme"`
			Behavior      string            `json:"behavior"`
			PreTokenizers []json.RawMessage `json:"pretokenizers"`
		}
		if err := json.Unmarshal(j.PreTokenizer, &p); err != nil {
			return nil, fmt.Errorf("tokenizer: pre_tokenizer: %w", err)
		}
		switch p.Type {
		case "Split":
			// Gemma splits on spaces, keeping each one with the next word;
			// BPE never merges across a split.
			if p.Pattern.String != " " {
				return nil, fmt.Errorf("tokenizer: split pattern %q is not supported", p.Pattern.String)
			}
			t.splitSpaces = true
		case "Metaspace":
			t.replace = append(t.replace, [2]string{" ", p.Replacement})
			if p.PrependScheme == "always" || p.PrependScheme == "first" {
				t.prepend = p.Replacement
			}
			t.splitSpaces = true
		default:
			return nil, fmt.Errorf("tokenizer: pre-tokenizer %s is not supported", p.Type)
		}
	}
	if len(j.PostProcessor) > 0 && string(j.PostProcessor) != "null" {
		var p struct {
			Type   string `json:"type"`
			Single []struct {
				SpecialToken *struct {
					ID string `json:"id"`
				} `json:"SpecialToken"`
				Sequence *struct{} `json:"Sequence"`
			} `json:"single"`
			SpecialTokens map[string]struct {
				IDs []int64 `json:"ids"`
			} `json:"special_tokens"`
		}
		if err := json.Unmarshal(j.PostProcessor, &p); err != nil {
			return nil, fmt.Errorf("tokenizer: post_processor: %w", err)
		}
		if p.Type != "TemplateProcessing" {
			return nil, fmt.Errorf("tokenizer: post-processor %s is not supported", p.Type)
		}
		seen := false
		for _, part := range p.Single {
			switch {
			case part.Sequence != nil:
				seen = true
			case part.SpecialToken != nil:
				ids := p.SpecialTokens[part.SpecialToken.ID].IDs
				if seen {
					t.after = append(t.after, ids...)
				} else {
					t.before = append(t.before, ids...)
				}
			}
		}
	}
	return t, nil
}

func (t *Tokenizer) addNorm(n normJSON) error {
	switch n.Type {
	case "Sequence":
		for _, s := range n.Normalizers {
			if err := t.addNorm(s); err != nil {
				return err
			}
		}
	case "Replace":
		t.replace = append(t.replace, [2]string{n.Pattern.String, n.Content})
	case "Prepend":
		t.prepend = n.Prepend
	case "Lowercase":
		t.lower = true
	case "NFC", "NFKC", "NFD", "NFKD":
		// Search queries are short and typed; leave them as they are.
	default:
		return fmt.Errorf("tokenizer: normalizer %s is not supported", n.Type)
	}
	return nil
}

// Encode returns the text's tokens, padded with pad or cut to length.
func (t *Tokenizer) Encode(text string, length int, pad int64) []int64 {
	if t.lower {
		text = strings.ToLower(text)
	}
	if text != "" {
		text = t.prepend + text
	}
	for _, r := range t.replace {
		text = strings.ReplaceAll(text, r[0], r[1])
	}
	ids := append([]int64(nil), t.before...)
	for _, word := range t.words(text) {
		ids = append(ids, t.bpe(word)...)
	}
	ids = append(ids, t.after...)
	if len(ids) > length {
		// Keep the closing special tokens, as the reference tokenizer
		// truncates the text before adding them.
		keep := length - len(t.after)
		ids = append(ids[:keep:keep], t.after...)
	}
	for len(ids) < length {
		ids = append(ids, pad)
	}
	return ids
}

// words splits text where the pre-tokeniser does: before each space
// marker (or space), which stays with the word after it.
func (t *Tokenizer) words(text string) []string {
	if !t.splitSpaces || text == "" {
		if text == "" {
			return nil
		}
		return []string{text}
	}
	marker := " "
	if len(t.replace) > 0 {
		marker = t.replace[len(t.replace)-1][1]
		for _, r := range t.replace {
			if r[0] == " " {
				marker = r[1]
			}
		}
	}
	var out []string
	start := 0
	for i := 0; i < len(text); {
		if i > start && strings.HasPrefix(text[i:], marker) {
			out = append(out, text[start:i])
			start = i
		}
		_, n := utf8.DecodeRuneInString(text[i:])
		i += n
	}
	return append(out, text[start:])
}

// bpe merges a word's characters by the merge ranks, lowest first.
func (t *Tokenizer) bpe(word string) []int64 {
	if id, ok := t.vocab[word]; ok {
		return []int64{id}
	}
	var parts []string
	for _, r := range word {
		parts = append(parts, string(r))
	}
	for len(parts) > 1 {
		best, at := -1, -1
		for i := 0; i+1 < len(parts); i++ {
			if r, ok := t.ranks[[2]string{parts[i], parts[i+1]}]; ok && (best < 0 || r < best) {
				best, at = r, i
			}
		}
		if at < 0 {
			break
		}
		merged := parts[at] + parts[at+1]
		parts = append(parts[:at+1], parts[at+2:]...)
		parts[at] = merged
	}
	var ids []int64
	for _, p := range parts {
		if id, ok := t.vocab[p]; ok {
			ids = append(ids, id)
			continue
		}
		if t.byteFall {
			for _, b := range []byte(p) {
				if id, ok := t.vocab[fmt.Sprintf("<0x%02X>", b)]; ok {
					ids = append(ids, id)
				}
			}
			continue
		}
		if t.unk >= 0 {
			ids = append(ids, t.unk)
		}
	}
	return ids
}
