// Package eval measures how well a model does ugrammar's job: it runs the golden cases through the app's own
// engine, grades every answer, and puts runs side by side.
package eval

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Case is one golden text. No Good means the text is already right and must come back as it is.
type Case struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"` // mistake, correct, code, name or trap
	Text       string   `json:"text"`
	Good       []string `json:"good,omitempty"` // right answers, the most natural first
	Keep       []string `json:"keep,omitempty"` // must survive letter for letter: names, code, line breaks
	Dictionary []string `json:"dictionary,omitempty"`
}

// ParseLines reads one JSON value per line.
func ParseLines[T any](b []byte) ([]T, error) {
	var out []T
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		out = append(out, v)
	}
	return out, sc.Err()
}

// Answer is what a model did with one case, and its grades.
type Answer struct {
	Case   Case     `json:"case"`
	Output string   `json:"output"`
	Notes  []string `json:"notes,omitempty"`
	Error  string   `json:"error,omitempty"` // the app would have shown this instead of a fix
	Ms     int64    `json:"ms"`
	Tokens int      `json:"tokens"` // written by the model
	USD    float64  `json:"usd"`
	// Verdict is the judge's, for what plain code cannot decide.
	Verdict *Verdict `json:"verdict,omitempty"`
}

// exact: the answer is one of the known right ones, or an already right text left alone.
func (a Answer) exact() bool {
	if a.Error != "" {
		return false
	}
	if len(a.Case.Good) == 0 {
		return a.Output == a.Case.Text
	}
	return slices.Contains(a.Case.Good, a.Output)
}

// graded is false for an answer only a judge could settle, when none did.
func (a Answer) graded() bool {
	return a.Error != "" || a.exact() || a.Verdict != nil || isRight(a) || len(a.Lost()) > 0
}

// Lost is what the answer had to keep and did not.
func (a Answer) Lost() []string {
	var lost []string
	for _, k := range a.Case.Keep {
		if a.Error == "" && strings.Count(a.Output, k) < strings.Count(a.Case.Text, k) {
			lost = append(lost, k)
		}
	}
	return lost
}

// Right: everything wrong was fixed, and nothing else touched.
func (a Answer) Right() bool {
	if len(a.Lost()) > 0 {
		return false
	}
	return a.exact() || len(a.Case.Good) > 0 && a.Verdict != nil && a.Verdict.Fixed && a.Verdict.Faithful
}

// NeedsJudge: plain code cannot settle this answer, or it has reasons to check.
func (a Answer) NeedsJudge() bool {
	return a.Error == "" && len(a.Case.Good) > 0 && (!a.exact() || len(a.Notes) > 0)
}
