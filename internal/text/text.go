// Package text holds string helpers shared by the checker. Offsets across the app are UTF-16 code
// units, because macOS Accessibility ranges are.
package text

import (
	"strings"
	"unicode/utf16"
)

// JSSpaceClass is a regexp class equal to IsSpace.
const JSSpaceClass = `[\t\n\x0B\x0C\r \x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}]`

// IsSpace is JavaScript's \s, which the web UI uses. It differs from unicode.IsSpace on U+0085 (not
// a space here) and U+FEFF (a space here).
func IsSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0D, r == 0x20, r == 0xA0, r == 0x1680, r >= 0x2000 && r <= 0x200A,
		r == 0x2028, r == 0x2029, r == 0x202F, r == 0x205F, r == 0x3000, r == 0xFEFF:
		return true
	}
	return false
}

func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

func Fields(s string) []string { return strings.FieldsFunc(s, IsSpace) }

func ToUTF16(s string) []uint16 { return utf16.Encode([]rune(s)) }

// FromUTF16 turns lone surrogates into U+FFFD.
func FromUTF16(u []uint16) string { return string(utf16.Decode(u)) }

func Len16(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}
