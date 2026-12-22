package security

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxInputLength is the maximum allowed length for user text input.
const MaxInputLength = 32000

// ValidateInput runs the input validation pipeline on user-provided text.
func ValidateInput(input string) error {
	if err := validateLength(input); err != nil {
		return err
	}
	if err := validateUTF8(input); err != nil {
		return err
	}
	if err := detectZeroWidthChars(input); err != nil {
		return err
	}
	return nil
}

// NormalizeInput returns the main text the classifier reads: accents composed,
// HTML tags removed, entities decoded, invisible characters removed, and spaces
// and line breaks made plain.
func NormalizeInput(input string) string {
	return plainText(decodeInput(input), true)
}

// decodeInput composes accents, removes HTML tags and decodes entities. NFC does
// not map look-alike characters onto each other.
func decodeInput(input string) string {
	return stripHTML(norm.NFC.String(input))
}

func validateLength(input string) error {
	if len(input) > MaxInputLength {
		return fmt.Errorf("input exceeds maximum length of %d characters", MaxInputLength)
	}
	if len(strings.TrimSpace(input)) == 0 {
		return fmt.Errorf("input must not be empty")
	}
	return nil
}

func validateUTF8(input string) error {
	if !utf8.ValidString(input) {
		return fmt.Errorf("input contains invalid UTF-8")
	}
	return nil
}

// detectZeroWidthChars refuses control characters other than tab and line
// breaks, and invisible formatting characters. The zero-width joiner and
// non-joiner are accepted where they belong: after an emoji, and in scripts that
// use them to shape words. Soft hyphens, direction marks and the flags of
// England, Scotland and Wales are accepted too.
func detectZeroWidthChars(input string) error {
	var prev rune // last character that is not a combining mark
	for _, r := range regionFlags.Replace(input) {
		if isTextMark(r) {
			continue
		}
		if unicode.IsControl(r) && !strings.ContainsRune("\t\n\v\f\r", r) {
			return fmt.Errorf("input contains control characters")
		}
		if r == '\u200B' || r == '\uFEFF' {
			return fmt.Errorf("input contains zero-width characters")
		}
		if r == '\u200C' || r == '\u200D' {
			if !unicode.In(prev, joinerScripts...) && prev != tatweel {
				return fmt.Errorf("input contains zero-width characters")
			}
		} else if unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("input contains invisible formatting characters")
		}
		if !unicode.IsMark(r) {
			prev = r
		}
	}
	return nil
}

// tatweel stretches Arabic words. Unicode does not assign it to one script.
const tatweel = '\u0640'

// isTextMark reports whether r is a soft hyphen or a left-to-right, right-to-left
// or Arabic letter mark. They are invisible but common in ordinary text.
func isTextMark(r rune) bool {
	return r == '\u00AD' || r == '\u200E' || r == '\u200F' || r == '\u061C'
}

// regionFlags reduces the three flags spelled with invisible tag characters to
// a plain black flag. Tag characters anywhere else can hide text.
var regionFlags = strings.NewReplacer(
	"\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "\U0001F3F4", // England
	"\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", "\U0001F3F4", // Scotland
	"\U0001F3F4\U000E0067\U000E0062\U000E0077\U000E006C\U000E0073\U000E007F", "\U0001F3F4", // Wales
)

// joinerScripts are the symbols and scripts in which a joiner is normal.
// So and Sk cover emoji and their skin tones.
var joinerScripts = []*unicode.RangeTable{
	unicode.So, unicode.Sk,
	unicode.Arabic, unicode.Syriac, unicode.Mongolian,
	unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil,
	unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Khmer, unicode.Myanmar,
}

var htmlTagPattern = regexp.MustCompile(`</?[a-zA-Z][^>]*>|<[a-zA-Z]*\s*/>`)

func stripHTML(input string) string {
	stripped := htmlTagPattern.ReplaceAllString(input, "")
	return html.UnescapeString(stripped)
}
