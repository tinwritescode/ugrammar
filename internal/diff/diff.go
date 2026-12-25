// Package diff compares a sentence with its corrected form, word by word.
package diff

import (
	"strings"

	"github.com/tinwritescode/ugrammar/internal/text"
)

type Kind string

const (
	Equal  Kind = "equal"
	Delete Kind = "delete"
	Insert Kind = "insert"
)

var Kinds = []Kind{Equal, Delete, Insert}

type Op struct {
	Kind Kind   `json:"type"`
	Text string `json:"text"`
}

// tokenize splits s into runs of whitespace and runs of anything else, so ops rebuild both texts exactly.
func tokenize(s string) []string {
	var out []string
	start, prev := 0, false
	for i, r := range s {
		space := text.IsSpace(r)
		if i > 0 && space != prev {
			out = append(out, s[start:i])
			start = i
		}
		prev = space
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Words returns the ops that turn a into b. The result is never nil, so it encodes as a JSON array.
func Words(a, b string) []Op {
	x, y := tokenize(a), tokenize(b)
	n, m := len(x), len(y)
	// lcs[i][j]: longest common subsequence of x[i:] and y[j:].
	lcs := make([][]int32, n+1)
	cells := make([]int32, (n+1)*(m+1))
	for i := range lcs {
		lcs[i] = cells[i*(m+1) : (i+1)*(m+1)]
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}

	ops := []Op{}
	push := func(k Kind, s string) {
		if last := len(ops) - 1; last >= 0 && ops[last].Kind == k {
			ops[last].Text += s
			return
		}
		ops = append(ops, Op{k, s})
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case x[i] == y[j]:
			push(Equal, x[i])
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			push(Delete, x[i])
			i++
		default:
			push(Insert, y[j])
			j++
		}
	}
	for ; i < n; i++ {
		push(Delete, x[i])
	}
	for ; j < m; j++ {
		push(Insert, y[j])
	}
	return ops
}

// Apply is the original text with every fix applied except the skipped ones. A fix is one run of
// deletes and inserts between equal text, numbered from 0 the way the popover counts them.
func Apply(ops []Op, skipped map[int]bool) string {
	var out strings.Builder
	fix := -1
	for i, op := range ops {
		if op.Kind == Equal {
			out.WriteString(op.Text)
			continue
		}
		if i == 0 || ops[i-1].Kind == Equal {
			fix++
		}
		if (op.Kind == Delete) == skipped[fix] {
			out.WriteString(op.Text)
		}
	}
	return out.String()
}

// Span is one changed region of the original text.
type Span struct {
	Start, End            int // UTF-16 offsets
	Original, Replacement string
}

// Spans merges adjacent deletes and inserts into replacements.
func Spans(original, corrected string) []Span {
	var out []Span
	var cur *Span
	pos := 0
	open := func() *Span {
		if cur == nil {
			cur = &Span{Start: pos, End: pos}
		}
		return cur
	}
	flush := func() {
		if cur != nil {
			out = append(out, cur.trimmed())
			cur = nil
		}
	}
	for _, op := range Words(original, corrected) {
		switch op.Kind {
		case Equal:
			flush()
			pos += text.Len16(op.Text)
		case Delete:
			s := open()
			s.Original += op.Text
			pos += text.Len16(op.Text)
			s.End = pos
		case Insert:
			open().Replacement += op.Text
		}
	}
	flush()
	return out
}

// trimmed drops shared leading and trailing whitespace, so each fix hugs its word.
func (s Span) trimmed() Span {
	lead := s.Original[:len(s.Original)-len(strings.TrimLeftFunc(s.Original, text.IsSpace))]
	if lead != "" && strings.HasPrefix(s.Replacement, lead) {
		s.Start += text.Len16(lead)
		s.Original, s.Replacement = s.Original[len(lead):], s.Replacement[len(lead):]
	}
	trail := s.Original[len(strings.TrimRightFunc(s.Original, text.IsSpace)):]
	if trail != "" && strings.HasSuffix(s.Replacement, trail) {
		s.End -= text.Len16(trail)
		s.Original = strings.TrimSuffix(s.Original, trail)
		s.Replacement = strings.TrimSuffix(s.Replacement, trail)
	}
	return s
}
