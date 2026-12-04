package models

import (
	"container/heap"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The Immich exports ship Hugging Face's tokenizer.json rather than a
// SentencePiece protobuf. All three towers use the same Gemma BPE vocabulary.
type tokenPair struct{ left, right int }
type mergeRule struct{ rank, id int }
type addedToken struct {
	Content string `json:"content"`
	ID      int    `json:"id"`
}
type gemmaTokenizer struct {
	vocab    map[string]int
	merges   map[tokenPair]mergeRule
	special  map[byte][]addedToken
	bytes    [256]int
	pad, eos int
}

func loadGemma(path string) (*gemmaTokenizer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cfg struct {
		Model struct {
			Type         string         `json:"type"`
			Vocab        map[string]int `json:"vocab"`
			Merges       [][2]string    `json:"merges"`
			ByteFallback bool           `json:"byte_fallback"`
		} `json:"model"`
		Added []addedToken `json:"added_tokens"`
	}
	if err := json.UnmarshalRead(f, &cfg); err != nil {
		return nil, err
	}
	v := cfg.Model.Vocab
	if cfg.Model.Type != "BPE" || !cfg.Model.ByteFallback || len(v) == 0 {
		return nil, errors.New("expected Gemma BPE tokenizer with byte fallback")
	}
	t := &gemmaTokenizer{vocab: v, merges: make(map[tokenPair]mergeRule, len(cfg.Model.Merges)), special: map[byte][]addedToken{}}
	pad, hasPad := v["<pad>"]
	eos, hasEOS := v["<eos>"]
	if !hasPad || !hasEOS {
		return nil, errors.New("tokenizer missing padding or EOS token")
	}
	t.pad, t.eos = pad, eos
	for i := range t.bytes {
		id, ok := v[fmt.Sprintf("<0x%02X>", i)]
		// Gemma spells its tab byte as a literal tab in the HF vocabulary.
		if !ok && i < utf8.RuneSelf {
			id, ok = v[string(rune(i))]
		}
		if !ok {
			return nil, errors.New("incomplete byte fallback vocabulary")
		}
		t.bytes[i] = id
	}
	for rank, pair := range cfg.Model.Merges {
		left, okL := v[pair[0]]
		right, okR := v[pair[1]]
		id, ok := v[pair[0]+pair[1]]
		if !ok || !okL || !okR {
			return nil, fmt.Errorf("invalid Gemma merge at rank %d", rank)
		}
		t.merges[tokenPair{left, right}] = mergeRule{rank, id}
	}
	for _, a := range cfg.Added {
		if a.Content != "" {
			k := a.Content[0]
			t.special[k] = append(t.special[k], a)
		}
	}
	for _, group := range t.special {
		sort.Slice(group, func(i, j int) bool { return len(group[i].Content) > len(group[j].Content) })
	}
	return t, nil
}

type symbol struct{ id, prev, next int }
type candidate struct{ left, right, rank, id int }
type mergeQueue []candidate

func (q mergeQueue) Len() int { return len(q) }
func (q mergeQueue) Less(i, j int) bool {
	if q[i].rank == q[j].rank {
		return q[i].left < q[j].left
	}
	return q[i].rank < q[j].rank
}
func (q mergeQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *mergeQueue) Push(x any)   { *q = append(*q, x.(candidate)) }
func (q *mergeQueue) Pop() any {
	last := len(*q) - 1
	x := (*q)[last]
	*q = (*q)[:last]
	return x
}

func (t *gemmaTokenizer) segment(text string, ids []int) []int {
	if text == "" || len(ids) >= 63 {
		return ids
	}
	var symbols []symbol
	add := func(id int) { i := len(symbols); symbols = append(symbols, symbol{id, i - 1, i + 1}) }
	for _, r := range text {
		piece := string(r)
		if r == ' ' {
			piece = "▁"
		}
		if id, ok := t.vocab[piece]; ok {
			add(id)
		} else {
			for i := 0; i < len(piece); i++ {
				add(t.bytes[piece[i]])
			}
		}
	}
	symbols[len(symbols)-1].next = -1
	q := mergeQueue{}
	enqueue := func(i int) {
		if i < 0 {
			return
		}
		j := symbols[i].next
		if j < 0 {
			return
		}
		if rule, ok := t.merges[tokenPair{symbols[i].id, symbols[j].id}]; ok {
			heap.Push(&q, candidate{i, j, rule.rank, rule.id})
		}
	}
	for i := range symbols {
		enqueue(i)
	}
	for len(q) > 0 {
		c := heap.Pop(&q).(candidate)
		left, right := &symbols[c.left], &symbols[c.right]
		if left.next != c.right {
			continue
		}
		rule, ok := t.merges[tokenPair{left.id, right.id}]
		if !ok || rule.rank != c.rank {
			continue
		}
		left.id, left.next = c.id, right.next
		if right.next >= 0 {
			symbols[right.next].prev = c.left
		}
		right.next = -1
		enqueue(left.prev)
		enqueue(c.left)
	}
	for i := 0; i >= 0 && len(ids) < 63; i = symbols[i].next {
		ids = append(ids, symbols[i].id)
	}
	return ids
}

func (t *gemmaTokenizer) encode(text string, canonicalize bool) (ids, mask [64]int64) {
	text = strings.ToLower(text)
	if canonicalize {
		text = strings.Join(strings.Fields(text), " ")
		text = strings.Map(func(r rune) rune {
			if r <= unicode.MaxASCII && (r >= '!' && r <= '/' || r >= ':' && r <= '@' || r >= '[' && r <= '`' || r >= '{' && r <= '~') {
				return -1
			}
			return r
		}, text)
	}
	var tokens []int
	// Added tokens are matched longest-first before space normalization and BPE.
	start := 0
	for i := 0; i < len(text) && len(tokens) < 63; {
		var match addedToken
		for _, a := range t.special[text[i]] {
			if strings.HasPrefix(text[i:], a.Content) {
				match = a
				break
			}
		}
		if match.Content == "" {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		tokens = t.segment(text[start:i], tokens)
		if len(tokens) < 63 {
			tokens = append(tokens, match.ID)
		}
		i += len(match.Content)
		start = i
	}
	tokens = t.segment(text[start:], tokens)
	tokens = append(tokens, t.eos)
	for i := range ids {
		ids[i] = int64(t.pad)
	}
	for i, id := range tokens {
		ids[i], mask[i] = int64(id), 1
	}
	return ids, mask
}
