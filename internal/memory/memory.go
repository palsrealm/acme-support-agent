// Package memory retrieves staff-written knowledge notes for a customer
// message. The assistant reads notes; only staff write them (data/memory.json),
// so the bot cannot rewrite its own knowledge.
package memory

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"unicode"
)

// Note is one staff-written knowledge note.
type Note struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Body  string   `json:"body"`
	Tags  []string `json:"tags"`
}

// Index is a small keyword index over notes.
type Index struct{ notes []Note }

// Load reads notes from fsys.
func Load(fsys fs.FS, path string) (*Index, error) {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Notes []Note `json:"notes"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &Index{notes: f.Notes}, nil
}

// Notes returns every note (admin).
func (x *Index) Notes() []Note { return append([]Note(nil), x.notes...) }

// Retrieve returns up to k notes that match the query. Tags weigh most, then
// title words, then body words; notes below the threshold are dropped so an
// off-topic message gets no notes rather than noise.
func (x *Index) Retrieve(query string, k int) []Note {
	words := tokens(query)
	if len(words) == 0 {
		return nil
	}
	type scored struct {
		note  Note
		score float64
	}
	var hits []scored
	for _, n := range x.notes {
		tags := setOf(n.Tags)
		title := tokens(n.Title)
		body := tokens(n.Body)
		var s float64
		for w := range words {
			switch {
			case tags[w]:
				s += 3
			case title[w]:
				s += 1.5
			case body[w]:
				s += 0.5
			}
		}
		if s >= 3 {
			hits = append(hits, scored{n, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]Note, 0, k)
	for i := 0; i < len(hits) && i < k; i++ {
		out = append(out, hits[i].note)
	}
	return out
}

var stop = setOf([]string{"the", "and", "for", "you", "your", "can", "what", "how", "are", "does", "with", "this", "that", "have", "from", "was", "not", "but", "any", "our", "about", "please", "could", "would", "want", "need", "there", "when", "will", "into"})

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) >= 3 && !stop[w] {
			out[w] = true
		}
	}
	return out
}

func setOf(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[strings.ToLower(s)] = true
	}
	return m
}
