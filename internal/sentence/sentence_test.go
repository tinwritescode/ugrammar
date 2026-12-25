package sentence

import (
	"testing"

	"github.com/tinwritescode/ugrammar/internal/text"
)

func TestSentences(t *testing.T) {
	type find func([]uint16, int) (Range, bool)
	const end = -1 // caret at the end of the text
	for _, c := range []struct {
		name  string
		f     find
		text  string
		caret int
		want  string // "" = none
	}{
		{"just finished", Ended, "Hello there. I has a cat.", end, "I has a cat."},
		{"trailing space", Ended, "I has a cat. ", end, "I has a cat."},
		{"newline", Ended, "I has a cat\n", end, "I has a cat"},
		{"mid sentence", Ended, "I has a cat", end, ""},
		{"too short", Ended, "Hi there.", end, ""},
		{"decimal", Ended, "The price is 3.5 dollars today.", end, "The price is 3.5 dollars today."},
		{"caret at 0", Ended, "I has a cat.", 0, ""},
		{"caret past the end", Ended, "I has a cat.", 13, ""},
		{"blank", Ended, "  \n", end, ""},
		{"UTF-16 offsets", Ended, "Xin chào 👋. Tôi có một con mèo.", end, "Tôi có một con mèo."},
		{"unfinished", AtCaret, "Hello there. She dont like it", end, "She dont like it"},
		{"unfinished, space", AtCaret, "She dont like it ", end, "She dont like it"},
		{"text on later lines", AtCaret, "She dont like\n\nBest, Tin", 13, "She dont like"},
		{"caret mid-word", AtCaret, "She dont like it", 10, ""},
		{"caret mid-line", AtCaret, "She dont like it", 8, ""},
		{"unfinished, short", AtCaret, "Hi there", end, ""},
		{"finished, more after", AtCaret, "I has a cat. Then", 12, "I has a cat."},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := text.ToUTF16(c.text)
			caret := c.caret
			if caret == end {
				caret = len(u)
			}
			r, ok := c.f(u, caret)
			if ok != (c.want != "") || r.Text != c.want {
				t.Fatalf("got %q (%v), want %q", r.Text, ok, c.want)
			}
			if ok && text.FromUTF16(u[r.Start:r.End]) != r.Text {
				t.Fatalf("range %d:%d does not cover %q", r.Start, r.End, r.Text)
			}
		})
	}
}
