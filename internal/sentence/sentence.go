// Package sentence finds the sentence the caret is at. Indices are UTF-16 units, like Accessibility ranges.
package sentence

import (
	"strings"

	"github.com/tinwritescode/ugrammar/internal/text"
)

// Terminators end a sentence.
const Terminators = ".?!"

// MinWords is the shortest sentence worth checking.
const MinWords = 3

type Range struct {
	Start, End int
	Text       string
}

func isTerminator(u uint16) bool { return strings.ContainsRune(Terminators, rune(u)) }

func isSpace(u uint16) bool { return text.IsSpace(rune(u)) }

// Ended is the sentence that ends at the caret: a terminator, or a newline, was just typed.
func Ended(t []uint16, caret int) (Range, bool) { return before(t, caret, true) }

// AtCaret also takes a sentence still being written, when nothing but whitespace follows the caret
// on its line (no word in progress, not editing mid-line).
func AtCaret(t []uint16, caret int) (Range, bool) { return before(t, caret, false) }

func before(t []uint16, caret int, finishedOnly bool) (Range, bool) {
	if caret <= 0 || caret > len(t) {
		return Range{}, false
	}
	// The last non-space character before the caret.
	end, sawNewline := caret, false
	for end > 0 && (t[end-1] == ' ' || t[end-1] == '\t' || t[end-1] == '\r' || t[end-1] == '\n') {
		sawNewline = sawNewline || t[end-1] == '\n'
		end--
	}
	if end == 0 {
		return Range{}, false
	}
	if !isTerminator(t[end-1]) && !sawNewline && (finishedOnly || !restOfLineBlank(t[caret:])) {
		return Range{}, false
	}
	// Back to the previous terminator followed by whitespace, a newline, or the start of the text.
	start := 0
	for k := end - 2; k >= 0; k-- {
		if t[k] == '\n' || (isTerminator(t[k]) && isSpace(t[k+1])) {
			start = k + 1
			break
		}
	}
	for start < end && isSpace(t[start]) {
		start++
	}
	s := text.FromUTF16(t[start:end])
	if len(text.Fields(s)) < MinWords {
		return Range{}, false
	}
	return Range{start, end, s}, true
}

func restOfLineBlank(t []uint16) bool {
	for _, u := range t {
		if u == '\n' {
			return true
		}
		if !isSpace(u) {
			return false
		}
	}
	return true
}
