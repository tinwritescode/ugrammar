// Package history keeps local counters of accepted fixes and checked words. It never leaves the machine
// and never holds sentences, only short word-level pairs.
package history

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/tinwritescode/ugrammar/internal/atomicfile"
	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/text"
)

// Insight is a mistake the user fixed more than once.
type Insight struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
	Note  string `json:"note,omitempty"`
}

const (
	maxInsights = 500
	maxPair     = 40 // UTF-16 units; longer pairs are not word-level
)

type entry struct {
	key string
	Insight
}

// Insights is stored in insights.json. Safe for concurrent use.
type Insights struct {
	path string
	mu   sync.Mutex
	// Oldest first, so ties in Top and eviction resolve the same way every time.
	entries []entry
}

func OpenInsights(dir string) *Insights {
	s := &Insights{path: filepath.Join(dir, "insights.json")}
	if b, err := os.ReadFile(s.path); err == nil {
		s.entries, _ = decodeOrdered(b)
	}
	return s
}

// decodeOrdered reads a JSON object keeping its key order.
func decodeOrdered(b []byte) ([]entry, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, err
	}
	var out []entry
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, _ := k.(string)
		e := entry{key: key}
		if err := d.Decode(&e.Insight); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *Insights) save() {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, e := range s.entries {
		if i > 0 {
			b.WriteByte(',')
		}
		_ = enc.Encode(e.key)
		b.Truncate(b.Len() - 1) // Encode ends with a newline
		b.WriteByte(':')
		_ = enc.Encode(e.Insight)
		b.Truncate(b.Len() - 1)
	}
	b.WriteByte('}')
	_ = atomicfile.Write(s.path, b.Bytes()) // counters only: losing one is not worth interrupting the user
}

// Record counts each word-level fix between original and corrected.
func (s *Insights) Record(original, corrected string, notes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range diff.Spans(original, corrected) {
		from, to := text.Trim(sp.Original), text.Trim(sp.Replacement)
		if (from == "" && to == "") || text.Len16(from) > maxPair || text.Len16(to) > maxPair {
			continue
		}
		lower := strings.ToLower(from)
		key := lower + "→" + strings.ToLower(to)
		i := slices.IndexFunc(s.entries, func(e entry) bool { return e.key == key })
		if i < 0 {
			i = len(s.entries)
			s.entries = append(s.entries, entry{key, Insight{From: from, To: to}})
		}
		s.entries[i].Count++
		if n := slices.IndexFunc(notes, func(n string) bool { return from != "" && strings.HasPrefix(strings.ToLower(n), lower) }); n >= 0 {
			s.entries[i].Note = notes[n]
		}
	}
	for len(s.entries) > maxInsights {
		least := 0
		for i, e := range s.entries {
			if e.Count < s.entries[least].Count {
				least = i
			}
		}
		s.entries = slices.Delete(s.entries, least, least+1)
	}
	s.save()
}

// Top is the n most repeated fixes; one-offs are left out. Never nil.
func (s *Insights) Top(n int) []Insight {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Insight{}
	for _, e := range s.entries {
		if e.Count >= 2 {
			out = append(out, e.Insight)
		}
	}
	slices.SortStableFunc(out, func(a, b Insight) int { return b.Count - a.Count })
	return out[:min(n, len(out))]
}

func (s *Insights) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = nil
	s.save()
}

type Week struct {
	Words int `json:"words"`
	Fixes int `json:"fixes"`
}

// WeekSummary is this week and the one before, for the menu-bar panel.
type WeekSummary struct {
	This Week `json:"this"`
	Last Week `json:"last"`
}

const keepWeeks = 8

// weekOf is a Monday-based week number; day 0 (1970-01-01) was a Thursday.
func weekOf(day int) int { return (day + 3) / 7 }

// Stats is stored in stats.json. Safe for concurrent use.
type Stats struct {
	path  string
	mu    sync.Mutex
	weeks map[int]Week
}

func OpenStats(dir string) *Stats {
	s := &Stats{path: filepath.Join(dir, "stats.json")}
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &s.weeks)
	}
	if s.weeks == nil {
		s.weeks = map[int]Week{}
	}
	return s
}

// Record adds to a week's totals. day is days since the Unix epoch.
func (s *Stats) Record(day, words, fixes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.weeks[weekOf(day)]
	w.Words += words
	w.Fixes += fixes
	s.weeks[weekOf(day)] = w
	for len(s.weeks) > keepWeeks {
		oldest := weekOf(day)
		for k := range s.weeks {
			oldest = min(oldest, k)
		}
		delete(s.weeks, oldest)
	}
	if b, err := json.Marshal(s.weeks); err == nil {
		_ = atomicfile.Write(s.path, b)
	}
}

func (s *Stats) Summary(day int) WeekSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return WeekSummary{This: s.weeks[weekOf(day)], Last: s.weeks[weekOf(day)-1]}
}
