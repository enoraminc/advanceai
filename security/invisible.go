package security

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// isInvisible reports whether r normally shows nothing: formatting characters,
// variation selectors, the grapheme joiner, Hangul fillers and blank braille.
func isInvisible(r rune) bool {
	return r == '\u2800' || unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// newlines turns every kind of line break into "\n".
var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u2028", "\n", "\u2029", "\n")

// plainText returns s with plain spaces and line breaks. Each invisible
// character is dropped if joined is true and becomes a space otherwise.
func plainText(s string, joined bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case isInvisible(r):
			if joined {
				return -1
			}
			return ' '
		case unicode.Is(unicode.Zs, r):
			return ' '
		}
		return r
	}, newlines.Replace(s))
}

// visibleText is text without its invisible characters and with plain spaces.
// Byte i of text came from the character at start[i]:end[i] of the original.
type visibleText struct {
	text       string
	start, end []int
}

func newVisibleText(s string) visibleText {
	var b strings.Builder
	var v visibleText
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		out := s[i : i+size]
		if unicode.Is(unicode.Zs, r) {
			out = " "
		}
		if !isInvisible(r) {
			b.WriteString(out)
			for range len(out) {
				v.start = append(v.start, i)
				v.end = append(v.end, i+size)
			}
		}
		i += size
	}
	v.text = b.String()
	return v
}
