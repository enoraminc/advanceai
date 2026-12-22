package security

import (
	"strings"
	"testing"
)

func TestNewPIIDetector(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	if d == nil {
		t.Fatal("expected non-nil detector")
	}
	if len(d.patterns) == 0 {
		t.Error("expected patterns to be populated")
	}
}

func TestDetect_SSN(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantCount  int
		wantDetect bool
	}{
		{
			name:       "valid SSN",
			input:      "My SSN is " + ssn("123", "45", "6789") + ".",
			wantCount:  1,
			wantDetect: true,
		},
		{
			name:       "multiple SSNs",
			input:      "SSN: " + ssn("456", "78", "9012") + " and also " + ssn("234", "56", "7890") + ".",
			wantCount:  2,
			wantDetect: true,
		},
		{
			name:       "invalid SSN area 000",
			input:      "My SSN is " + ssn("000", "12", "3456") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "invalid SSN area 666",
			input:      "My SSN is " + ssn("666", "12", "3456") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "invalid SSN area 900+",
			input:      "My SSN is " + ssn("900", "12", "3456") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "invalid SSN area 999",
			input:      "My SSN is " + ssn("999", "12", "3456") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "invalid SSN group 00",
			input:      "My SSN is " + ssn("123", "00", "6789") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "invalid SSN serial 0000",
			input:      "My SSN is " + ssn("123", "45", "0000") + ".",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "no SSN present",
			input:      "I have no sensitive data here.",
			wantCount:  0,
			wantDetect: false,
		},
		{
			name:       "phone number not SSN",
			input:      "Call me at 555-1234.",
			wantCount:  0,
			wantDetect: false,
		},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			ssnMatches := filterByType(matches, "ssn")
			if len(ssnMatches) != tt.wantCount {
				t.Errorf("SSN match count = %d, want %d (matches: %+v)", len(ssnMatches), tt.wantCount, ssnMatches)
			}
			hasSSN := len(ssnMatches) > 0
			if hasSSN != tt.wantDetect {
				t.Errorf("SSN detected = %v, want %v", hasSSN, tt.wantDetect)
			}
		})
	}
}

func TestValidateSSN(t *testing.T) {
	tests := []struct {
		ssn  string
		want bool
	}{
		{ssn("123", "45", "6789"), true},
		{ssn("001", "01", "0001"), true},
		{ssn("899", "99", "9999"), true},
		{ssn("000", "12", "3456"), false}, // Area 000
		{ssn("666", "12", "3456"), false}, // Area 666
		{ssn("900", "12", "3456"), false}, // Area 900+
		{ssn("950", "12", "3456"), false}, // Area 950
		{ssn("123", "00", "6789"), false}, // Group 00
		{ssn("123", "45", "0000"), false}, // Serial 0000
		{"1234567890", false},             // Wrong length (no dashes)
		{"12-345-67890", false},           // Wrong length (12 chars)
	}

	for _, tt := range tests {
		t.Run(tt.ssn, func(t *testing.T) {
			got := validateSSN(tt.ssn)
			if got != tt.want {
				t.Errorf("validateSSN(%q) = %v, want %v", tt.ssn, got, tt.want)
			}
		})
	}
}

func TestValidateLuhn(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"valid Visa", "4111111111111111", true},
		{"valid MC", "5500000000000004", true},
		{"valid Amex", "378282246310005", true},
		{"valid Discover", "6011111111111117", true},
		{"valid with spaces", "4111 1111 1111 1111", true},
		{"valid with dashes", "4111-1111-1111-1111", true},
		{"invalid checksum", "4111111111111112", false},
		{"too short", "123456789", false},
		{"too long", "41111111111111111111", false},
		{"all zeros", "0000000000000000", true}, // Actually passes Luhn
		{"random invalid", "1234567890123456", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validateLuhn(tt.input)
			if got != tt.want {
				t.Errorf("validateLuhn(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestDetect_CreditCard(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{
			name:       "valid Visa in text",
			input:      "Pay with card 4111111111111111 please.",
			wantDetect: true,
		},
		{
			name:       "valid card with spaces",
			input:      "Card: 4111 1111 1111 1111",
			wantDetect: true,
		},
		{
			name:       "invalid Luhn number",
			input:      "Not a card: 1234567890123456",
			wantDetect: false,
		},
		{
			name:       "no card",
			input:      "No credit card info here.",
			wantDetect: false,
		},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			ccMatches := filterByType(matches, "credit_card")
			hasCC := len(ccMatches) > 0
			if hasCC != tt.wantDetect {
				t.Errorf("credit_card detected = %v, want %v (matches: %+v)", hasCC, tt.wantDetect, matches)
			}
		})
	}
}

func TestDetect_Phone(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{"US format", "Call me at (555) 123-4567.", true},
		{"with country code", "Phone: +1-555-123-4567", true},
		{"dots separator", "Phone: 555.123.4567", true},
		{"no phone", "The temperature is 72 degrees.", false},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			phoneMatches := filterByType(matches, "phone_us")
			hasPhone := len(phoneMatches) > 0
			if hasPhone != tt.wantDetect {
				t.Errorf("phone detected = %v, want %v (all matches: %+v)", hasPhone, tt.wantDetect, matches)
			}
		})
	}
}

func TestDetect_Email(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{"standard email", "Contact user@example.com for info.", true},
		{"with plus", "Send to user+tag@mail.example.com please.", true},
		{"corporate", "Email john.doe@example.org", true},
		{"no email", "There is no email address here at all.", false},
		{"at sign only", "Sold @ auction for $50", false},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			emailMatches := filterByType(matches, "email")
			hasEmail := len(emailMatches) > 0
			if hasEmail != tt.wantDetect {
				t.Errorf("email detected = %v, want %v", hasEmail, tt.wantDetect)
			}
		})
	}
}

func TestDetect_IPAddress(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{"standard IP", "Server at 192.168.1.100 is down.", true},
		{"loopback", "Check 127.0.0.1 for the service.", true},
		{"max values", "IP is 255.255.255.255", true},
		{"invalid octet", "Address 999.999.999.999 is invalid.", false},
		{"no IP", "The server is hosted in the cloud.", false},
		{"partial IP", "Version 2.3.4 was released.", false},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			ipMatches := filterByType(matches, "ip_address")
			hasIP := len(ipMatches) > 0
			if hasIP != tt.wantDetect {
				t.Errorf("ip_address detected = %v, want %v (all matches: %+v)", hasIP, tt.wantDetect, matches)
			}
		})
	}
}

func TestDetect_InternalURL(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{"localhost", "Service running on http://localhost:8080", true},
		{"127.0.0.1", "Check http://127.0.0.1/health", true},
		{"10.x.x.x", "Connected to 10.0.0.5 on port 443", true},
		{"192.168.x.x", "Gateway: 192.168.1.1", true},
		{"172.16-31 range", "DB at 172.16.0.10", true},
		{".internal domain", "Access service.internal for docs", true},
		{"public IP", "Visit 8.8.8.8 for DNS", false},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			urlMatches := filterByType(matches, "internal_url")
			hasURL := len(urlMatches) > 0
			if hasURL != tt.wantDetect {
				t.Errorf("internal_url detected = %v, want %v (all matches: %+v)", hasURL, tt.wantDetect, matches)
			}
		})
	}
}

func TestDetect_APIKey(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantDetect bool
	}{
		{"OpenAI-like key", "Key: sk-" + strings.Repeat("a", 26), true},
		{"long sk key", "sk-" + strings.Repeat("a", 22), true},
		{"AWS access key", "AKIA" + strings.Repeat("A", 16), true},
		{"GitHub PAT", "ghp_" + strings.Repeat("a", 36), true},
		{"no key", "The API returned a 200 OK.", false},
		{"short sk", "sk-short", false},
	}

	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := d.Detect(tt.input)
			keyMatches := filterByType(matches, "api_key")
			hasKey := len(keyMatches) > 0
			if hasKey != tt.wantDetect {
				t.Errorf("api_key detected = %v, want %v (all matches: %+v)", hasKey, tt.wantDetect, matches)
			}
		})
	}
}

func TestFilter_RedactMode(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	input := "My SSN is " + ssn("123", "45", "6789") + " and email is user@example.com"

	filtered, matches, blocked := d.Filter(input)

	if blocked {
		t.Error("redact mode should not block")
	}
	if len(matches) == 0 {
		t.Fatal("expected matches to be found")
	}
	if strings.Contains(filtered, ssn("123", "45", "6789")) {
		t.Error("SSN should be redacted")
	}
	if strings.Contains(filtered, "user@example.com") {
		t.Error("email should be redacted")
	}
	if !strings.Contains(filtered, "[REDACTED:ssn]") {
		t.Error("expected [REDACTED:ssn] placeholder")
	}
	if !strings.Contains(filtered, "[REDACTED:email]") {
		t.Error("expected [REDACTED:email] placeholder")
	}
}

func TestFilter_BlockMode(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeBlock})
	input := "My SSN is " + ssn("123", "45", "6789") + "."

	filtered, matches, blocked := d.Filter(input)

	if !blocked {
		t.Error("block mode should block when PII found")
	}
	if filtered != "" {
		t.Errorf("block mode should return empty string, got %q", filtered)
	}
	if len(matches) == 0 {
		t.Error("expected matches even when blocked")
	}
}

func TestFilter_WarnMode(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})
	input := "My SSN is " + ssn("123", "45", "6789") + "."

	filtered, matches, blocked := d.Filter(input)

	if blocked {
		t.Error("warn mode should not block")
	}
	if filtered != input {
		t.Errorf("warn mode should pass through unchanged, got %q", filtered)
	}
	if len(matches) == 0 {
		t.Error("expected matches in warn mode")
	}
}

func TestFilter_NoMatches(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeBlock})
	input := "This is perfectly safe text with no PII."

	filtered, matches, blocked := d.Filter(input)

	if blocked {
		t.Error("should not block clean text")
	}
	if filtered != input {
		t.Errorf("clean text should pass through unchanged, got %q", filtered)
	}
	if len(matches) != 0 {
		t.Errorf("expected no matches, got %d", len(matches))
	}
}

func TestRedact_MultipleMatches(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	input := "SSN: " + ssn("123", "45", "6789") + ", Email: user@example.com, IP: 192.168.1.1"

	filtered, matches, _ := d.Filter(input)

	if len(matches) < 3 {
		t.Fatalf("expected at least 3 matches, got %d: %+v", len(matches), matches)
	}
	if strings.Contains(filtered, ssn("123", "45", "6789")) {
		t.Error("SSN should be redacted in multi-match scenario")
	}
	if strings.Contains(filtered, "user@example.com") {
		t.Error("email should be redacted in multi-match scenario")
	}
}

func TestRedact_EmptyMatches(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	result := d.redact("hello world", nil)
	if result != "hello world" {
		t.Errorf("redact with no matches should return original, got %q", result)
	}
}

func TestDetect_Confidence(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})

	// SSN has validation => higher confidence.
	ssnInput := "SSN: " + ssn("123", "45", "6789")
	ssnMatches := d.Detect(ssnInput)
	for _, m := range ssnMatches {
		if m.Type == "ssn" && m.Confidence != 0.95 {
			t.Errorf("SSN confidence should be 0.95 (has validator), got %f", m.Confidence)
		}
	}

	// Credit card with valid Luhn also has validation.
	ccInput := "Card: 4111111111111111"
	ccMatches := d.Detect(ccInput)
	for _, m := range ccMatches {
		if m.Type == "credit_card" && m.Confidence != 0.95 {
			t.Errorf("credit_card confidence should be 0.95 (has validator), got %f", m.Confidence)
		}
	}

	// Email has no validator => lower confidence.
	emailInput := "Email: user@example.com"
	emailMatches := d.Detect(emailInput)
	for _, m := range emailMatches {
		if m.Type == "email" && m.Confidence != 0.8 {
			t.Errorf("email confidence should be 0.8 (no validator), got %f", m.Confidence)
		}
	}
}

func TestDetect_MatchIndices(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})
	input := "SSN: " + ssn("123", "45", "6789")
	matches := d.Detect(input)

	ssnMatches := filterByType(matches, "ssn")
	if len(ssnMatches) != 1 {
		t.Fatalf("expected 1 SSN match, got %d", len(ssnMatches))
	}

	m := ssnMatches[0]
	extracted := input[m.StartIndex:m.EndIndex]
	if extracted != ssn("123", "45", "6789") {
		t.Errorf("match indices point to %q, want %q", extracted, ssn("123", "45", "6789"))
	}
	if m.Value != ssn("123", "45", "6789") {
		t.Errorf("match Value = %q, want %q", m.Value, ssn("123", "45", "6789"))
	}
}

func TestDetect_EmptyInput(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	matches := d.Detect("")
	if len(matches) != 0 {
		t.Errorf("expected no matches for empty input, got %d", len(matches))
	}
}

func TestFilter_DefaultMode(t *testing.T) {
	// Test that unknown mode defaults to redact behavior.
	d := NewPIIDetector(PIIConfig{Mode: PIIMode("unknown")})
	input := "My SSN is " + ssn("123", "45", "6789") + "."

	filtered, matches, blocked := d.Filter(input)

	if blocked {
		t.Error("default mode should not block")
	}
	if len(matches) == 0 {
		t.Fatal("expected matches")
	}
	if strings.Contains(filtered, ssn("123", "45", "6789")) {
		t.Error("default mode should redact PII")
	}
}

func filterByType(matches []PIIMatch, piiType string) []PIIMatch {
	var result []PIIMatch
	for _, m := range matches {
		if m.Type == piiType {
			result = append(result, m)
		}
	}
	return result
}

func TestFilter_OverlappingMatches(t *testing.T) {
	d := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	longHost := strings.Repeat("a", 40) + ".internal"
	for _, tt := range []struct{ in, want string }{
		{"see http://127.0.0.1/health now", "see [REDACTED:internal_url]/health now"},
		{"mail a@" + longHost, "mail [REDACTED:email]"},
		{"10.0.0.5 and 10.0.0.6", "[REDACTED:ip_address] and [REDACTED:ip_address]"},
	} {
		got, _, _ := d.Filter(tt.in)
		if got != tt.want {
			t.Errorf("Filter(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
