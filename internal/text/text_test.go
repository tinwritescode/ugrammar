package text

import (
	"regexp"
	"testing"
)

func TestSpaceMatchesJavaScript(t *testing.T) {
	re := regexp.MustCompile("^" + JSSpaceClass + "$")
	for r := rune(0); r <= 0xFFFF; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if re.MatchString(string(r)) != IsSpace(r) {
			t.Fatalf("U+%04X: class and predicate disagree", r)
		}
	}
	for _, r := range "\u0085\u180E\u200Ba😀" {
		if IsSpace(r) {
			t.Errorf("%q is not JS whitespace", r)
		}
	}
	if got := Trim("\uFEFF hi \u0085"); got != "hi \u0085" {
		t.Errorf("Trim = %q", got)
	}
}

func TestLengthsAreUTF16Units(t *testing.T) {
	for s, want := range map[string]int{"😀": 2, "Tiếng Việt": 10, "": 0} {
		if got := Len16(s); got != want || len(ToUTF16(s)) != want {
			t.Errorf("Len16(%q) = %d, want %d", s, got, want)
		}
	}
	if s := "Xin chào 👋"; FromUTF16(ToUTF16(s)) != s {
		t.Error("round trip changed the text")
	}
}
