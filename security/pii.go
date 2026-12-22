package security

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// PIIMode determines how detected PII is handled.
type PIIMode string

const (
	PIIModeRedact PIIMode = "redact" // Replace PII with [REDACTED]
	PIIModeBlock  PIIMode = "block"  // Block entire output if PII found
	PIIModeWarn   PIIMode = "warn"   // Log but pass through unchanged
)

// PIIConfig configures the PII detector behavior.
type PIIConfig struct {
	Mode PIIMode // How to handle detected PII
}

// PIIMatch represents a single PII detection in text.
type PIIMatch struct {
	Type       string  // ssn, credit_card, phone, email, ip_address, internal_url, api_key
	Value      string  // The matched text
	StartIndex int     // Start position in the original text
	EndIndex   int     // End position in the original text
	Confidence float64 // 0.0 to 1.0
}

// PIIDetector scans text for personally identifiable information.
type PIIDetector struct {
	patterns []piiPattern
	config   PIIConfig
}

type piiPattern struct {
	name     string
	regex    *regexp.Regexp
	validate func(match string) bool // Additional validation (e.g., Luhn for CC)
}

// NewPIIDetector creates a new PII detector with the given configuration.
func NewPIIDetector(config PIIConfig) *PIIDetector {
	d := &PIIDetector{config: config}
	d.patterns = []piiPattern{
		{
			name:     "ssn",
			regex:    regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`),
			validate: validateSSN,
		},
		{
			name:     "credit_card",
			regex:    regexp.MustCompile(`\b(?:(?:\d{4}[- ]?){3}\d{4}|3[47]\d{2}[- ]?\d{6}[- ]?\d{5})\b`),
			validate: validateLuhn,
		},
		{
			// Needs a separator, brackets or +1: a bare run of ten digits is more
			// often an order number or a timestamp.
			name:     "phone_us",
			regex:    regexp.MustCompile(`(?:\+?\b1[-.\s]?)?(?:\(\d{3}\)\s?|\b\d{3}[-.\s])\d{3}[-.\s]?\d{4}\b|\+1\d{10}\b`),
			validate: nil,
		},
		{
			name:     "email",
			regex:    regexp.MustCompile(`\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`),
			validate: nil,
		},
		{
			name:     "ip_address",
			regex:    regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\b`),
			validate: nil,
		},
		{
			name:     "internal_url",
			regex:    regexp.MustCompile(`\b(?:https?://)?(?:localhost|127\.0\.0\.1|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|[a-zA-Z0-9\-]+\.internal)\b`),
			validate: nil,
		},
		{
			name:     "api_key",
			regex:    regexp.MustCompile(`\b(?:sk-[a-zA-Z0-9_\-]{20,}|AIza[a-zA-Z0-9\-_]{35}|AKIA[A-Z0-9]{16}|gh[opsur]_[a-zA-Z0-9]{36,}|github_pat_[a-zA-Z0-9_]{22,})\b`),
			validate: nil,
		},
	}
	return d
}

// Detect scans text and returns all PII matches found. It also reads the text
// without its invisible characters, so that they cannot split a match; such a
// match covers the original text, invisible characters included.
func (d *PIIDetector) Detect(text string) []PIIMatch {
	matches := d.scan(text)
	visible := newVisibleText(text)
	if visible.text == text {
		return matches
	}
	found := d.scan(visible.text)
	byType := map[string][]PIIMatch{}
	for i := range found {
		m := &found[i]
		m.StartIndex, m.EndIndex = visible.start[m.StartIndex], visible.end[m.EndIndex-1]
		m.Value = text[m.StartIndex:m.EndIndex]
		byType[m.Type] = append(byType[m.Type], *m)
	}
	// Drop what the first scan found of the same item. Within a type both lists
	// are in text order without overlaps, so only the first match that ends at
	// or after o can cover it, and one pass over each list is enough.
	matches = slices.DeleteFunc(matches, func(o PIIMatch) bool {
		rest := byType[o.Type]
		for len(rest) > 0 && rest[0].EndIndex < o.EndIndex {
			rest = rest[1:]
		}
		byType[o.Type] = rest
		return len(rest) > 0 && rest[0].StartIndex <= o.StartIndex
	})
	return append(matches, found...)
}

// scan runs every pattern over text.
func (d *PIIDetector) scan(text string) []PIIMatch {
	var matches []PIIMatch
	for _, p := range d.patterns {
		locs := p.regex.FindAllStringIndex(text, -1)
		for _, loc := range locs {
			value := text[loc[0]:loc[1]]
			if p.validate != nil && !p.validate(value) {
				continue
			}
			confidence := 0.8
			if p.validate != nil {
				confidence = 0.95 // Higher confidence when validation passes
			}
			matches = append(matches, PIIMatch{
				Type:       p.name,
				Value:      value,
				StartIndex: loc[0],
				EndIndex:   loc[1],
				Confidence: confidence,
			})
		}
	}
	return matches
}

// Filter applies the configured mode to text containing PII.
// Returns the filtered text, matches found, and whether the output was blocked.
func (d *PIIDetector) Filter(text string) (filtered string, matches []PIIMatch, blocked bool) {
	matches = d.Detect(text)
	if len(matches) == 0 {
		return text, nil, false
	}

	switch d.config.Mode {
	case PIIModeBlock:
		return "", matches, true
	case PIIModeWarn:
		return text, matches, false
	case PIIModeRedact:
		return d.redact(text, matches), matches, false
	default:
		return d.redact(text, matches), matches, false
	}
}

// redact replaces PII matches with [REDACTED:<type>] placeholders. Matches that
// overlap (an IP address inside a URL, say) are replaced once, as a single span
// named after the match that starts first.
func (d *PIIDetector) redact(text string, matches []PIIMatch) string {
	sorted := append([]PIIMatch(nil), matches...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].StartIndex != sorted[j].StartIndex {
			return sorted[i].StartIndex < sorted[j].StartIndex
		}
		return sorted[i].EndIndex > sorted[j].EndIndex
	})

	var b strings.Builder
	pos := 0
	for i := 0; i < len(sorted); {
		first := sorted[i]
		end := first.EndIndex
		for i++; i < len(sorted) && sorted[i].StartIndex < end; i++ {
			end = max(end, sorted[i].EndIndex)
		}
		b.WriteString(text[pos:first.StartIndex])
		fmt.Fprintf(&b, "[REDACTED:%s]", first.Type)
		pos = end
	}
	b.WriteString(text[pos:])
	return b.String()
}

// validateSSN checks if a string looks like a valid SSN format.
// SSNs cannot start with 000, 666, or 900-999. Area must be 001-899 (excluding 666).
func validateSSN(s string) bool {
	if len(s) != 11 { // "XXX-XX-XXXX"
		return false
	}
	area := s[0:3]
	if area == "000" || area == "666" || area[0] == '9' {
		return false
	}
	group := s[4:6]
	if group == "00" {
		return false
	}
	serial := s[7:11]
	if serial == "0000" {
		return false
	}
	return true
}

// validateLuhn performs the Luhn checksum validation for credit card numbers.
func validateLuhn(s string) bool {
	// Strip spaces and dashes.
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)

	if len(digits) < 13 || len(digits) > 19 {
		return false
	}

	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}
