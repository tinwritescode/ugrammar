package i18n

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var placeholder = regexp.MustCompile(`\{\w+\}`)

// A message missing from one language, or one that lost a {value}, would reach the user blank or half filled.
func TestLanguagesHaveEveryMessageWithTheSameValues(t *testing.T) {
	en, vi := reflect.ValueOf(*For(EN)), reflect.ValueOf(*For(VI))
	for i := range en.NumField() {
		name, a, b := en.Type().Field(i).Name, en.Field(i).String(), vi.Field(i).String()
		if a == "" || b == "" {
			t.Errorf("%s is missing: en %q, vi %q", name, a, b)
		}
		x, y := placeholder.FindAllString(a, -1), placeholder.FindAllString(b, -1)
		slices.Sort(x)
		slices.Sort(y)
		if !slices.Equal(x, y) {
			t.Errorf("%s takes %v in English but %v in Vietnamese", name, x, y)
		}
	}
}

func TestFill(t *testing.T) {
	if got := Fill(For(VI).AutoWriteFailed, "hotkey", "⌥⌘G"); got != "Không sửa được, hãy chọn câu rồi bấm ⌥⌘G" {
		t.Error(got)
	}
	if got := Fill(For("").MenuFix, "hotkey", "⌥⌘G"); got != "Fix selection: ⌥⌘G" {
		t.Error(got)
	}
}

// The popover shows the happy mascot for messages ending in ✓.
func TestSuccessMessagesKeepTheCheckMark(t *testing.T) {
	for _, l := range Langs {
		if s := For(l); !strings.HasSuffix(s.NoErrors, "✓") || !strings.HasSuffix(s.Applied, "✓") {
			t.Errorf("%s: %q, %q", l, s.NoErrors, s.Applied)
		}
	}
}
