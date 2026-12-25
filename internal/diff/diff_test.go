package diff

import (
	"reflect"
	"slices"
	"testing"

	"github.com/tinwritescode/ugrammar/internal/text"
)

func rebuild(ops []Op, skip Kind) string {
	s := ""
	for _, o := range ops {
		if o.Kind != skip {
			s += o.Text
		}
	}
	return s
}

func TestWordsRebuildBothTexts(t *testing.T) {
	for _, c := range [][2]string{
		{"I has a apple.", "I have an apple."},
		{"Hi  there,\nhow r you?", "Hi  there,\nhow are you?"},
		{"a b", "a b"},
		{"", "new"},
		{"gone", ""},
		{" lead", "lead "},
	} {
		ops := Words(c[0], c[1])
		if got := rebuild(ops, Insert); got != c[0] {
			t.Errorf("original of %q = %q", c, got)
		}
		if got := rebuild(ops, Delete); got != c[1] {
			t.Errorf("corrected of %q = %q", c, got)
		}
	}
	if got := Words("a b", "a b"); !reflect.DeepEqual(got, []Op{{Equal, "a b"}}) {
		t.Errorf("identical texts: %v", got)
	}
}

func TestTokenizeUsesJSWhitespace(t *testing.T) {
	if got := tokenize("a\uFEFFb\u0085c"); !slices.Equal(got, []string{"a", "\uFEFF", "b\u0085c"}) {
		t.Errorf("tokens = %q", got)
	}
}

func TestApplySkipsFixes(t *testing.T) {
	d := Words("I has a apple.", "I have an apple.")
	lead := Words("i like it", "I like it.")
	for _, c := range []struct {
		ops  []Op
		skip []int
		want string
	}{
		{d, nil, "I have an apple."},
		{d, []int{1}, "I have a apple."},
		{d, []int{0}, "I has an apple."},
		{d, []int{0, 1}, "I has a apple."},
		{lead, []int{0}, "i like it."},
		{lead, []int{1}, "I like it"},
	} {
		skipped := map[int]bool{}
		for _, n := range c.skip {
			skipped[n] = true
		}
		if got := Apply(c.ops, skipped); got != c.want {
			t.Errorf("Apply(skip %v) = %q, want %q", c.skip, got, c.want)
		}
	}
}

func TestSpansPointIntoTheOriginal(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want []Span
	}{
		{"a b c", "a b c", nil},
		{
			"Hi team, I has attached the report. Please to review it before monday.",
			"Hi team, I have attached the report. Please review it before Monday.",
			[]Span{{11, 14, "has", "have"}, {43, 46, "to ", ""}, {63, 70, "monday.", "Monday."}},
		},
		{"😀 I has a cat", "😀 I have a cat", []Span{{5, 8, "has", "have"}}},
		{
			"Tiếng Việt rất hay, nhưng tôi has lỗi ở đây.",
			"Tiếng Việt rất hay, nhưng tôi have lỗi ở đây!",
			[]Span{{30, 33, "has", "have"}, {40, 44, "đây.", "đây!"}},
		},
	} {
		got := Spans(c.a, c.b)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Spans(%q) = %+v, want %+v", c.a, got, c.want)
		}
		for _, s := range got {
			if in := text.FromUTF16(text.ToUTF16(c.a)[s.Start:s.End]); in != s.Original {
				t.Errorf("%d:%d reads %q, want %q", s.Start, s.End, in, s.Original)
			}
		}
	}
}
