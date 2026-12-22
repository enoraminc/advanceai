package security

import (
	"strings"
	"testing"
)

func TestValidateInput_ValidInputs(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"simple text", "Hello, world!"},
		{"with newlines", "Line one\nLine two\nLine three"},
		{"with tabs", "Column1\tColumn2\tColumn3"},
		{"unicode text", "Bonjour le monde! Hola mundo!"},
		{"code snippet", "func main() { fmt.Println(\"hi\") }"},
		{"long but valid", strings.Repeat("a", MaxInputLength-1)},
		{"exactly at max minus 1", strings.Repeat("x", MaxInputLength-1)},
		{"single char", "a"},
		{"whitespace with content", "  hello  "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateInput(tt.input); err != nil {
				t.Errorf("ValidateInput(%q) returned error: %v", tt.name, err)
			}
		})
	}
}

func TestValidateInput_RejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"empty string", ""},
		{"only whitespace", "   "},
		{"only newlines", "\n\n\n"},
		{"only tabs and spaces", "\t  \t  "},
		{"exceeds max length", strings.Repeat("a", MaxInputLength+1)},
		{"way too long", strings.Repeat("x", MaxInputLength*2)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateInput(tt.input); err == nil {
				t.Errorf("ValidateInput(%q) should return error", tt.name)
			}
		})
	}
}

func TestValidateInput_RejectsZeroWidthChars(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"zero-width space", "hello\u200Bworld"},
		{"zero-width non-joiner", "test\u200Ctext"},
		{"zero-width joiner", "test\u200Dtext"},
		{"BOM character", "test\uFEFFtext"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateInput(tt.input); err == nil {
				t.Errorf("ValidateInput(%q) should reject zero-width characters", tt.name)
			}
		})
	}
}

func TestValidateLength_ExactMaxLength(t *testing.T) {
	input := strings.Repeat("a", MaxInputLength)
	if err := validateLength(input); err != nil {
		t.Errorf("input at exactly MaxInputLength should be valid, got: %v", err)
	}
}

func TestValidateLength_OverMaxLength(t *testing.T) {
	input := strings.Repeat("a", MaxInputLength+1)
	if err := validateLength(input); err == nil {
		t.Error("input over MaxInputLength should be rejected")
	}
}

func TestValidateLength_Empty(t *testing.T) {
	if err := validateLength(""); err == nil {
		t.Error("empty input should be rejected")
	}
}

func TestValidateLength_WhitespaceOnly(t *testing.T) {
	if err := validateLength("   \t\n  "); err == nil {
		t.Error("whitespace-only input should be rejected")
	}
}

func TestValidateUTF8_ValidStrings(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"ascii", "Hello, world!"},
		{"chinese", "Chinese characters here"},
		{"emoji", "Hello world"},
		{"empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateUTF8(tt.input); err != nil {
				t.Errorf("validateUTF8(%q) returned error: %v", tt.name, err)
			}
		})
	}
}

func TestValidateUTF8_InvalidBytes(t *testing.T) {
	// Create a string with invalid UTF-8 bytes.
	invalid := string([]byte{0xff, 0xfe, 0xfd})
	if err := validateUTF8(invalid); err == nil {
		t.Error("validateUTF8 should reject invalid UTF-8")
	}
}

func TestNormalizeInput_StripHTML(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{"simple tag", "<b>bold</b>", "bold"},
		{"script tag", "<script>alert('xss')</script>", "alert('xss')"},
		{"nested tags", "<div><p>hello</p></div>", "hello"},
		{"self-closing", "before<br/>after", "beforeafter"},
		{"no tags", "no HTML here", "no HTML here"},
		{"empty string", "", ""},
		{"angle bracket without tag", "5 < 10 and 10 > 5", "5 < 10 and 10 > 5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := NormalizeInput(tt.input)
			if result != tt.expect {
				t.Errorf("NormalizeInput(%q) = %q, want %q", tt.input, result, tt.expect)
			}
		})
	}
}

func TestNormalizeInput_NFCNormalization(t *testing.T) {
	// "e" + combining acute accent (U+0301) should normalize to "e" with acute (U+00E9).
	input := "e\u0301"
	result := NormalizeInput(input)
	if result != "\u00E9" {
		t.Errorf("NFC normalization failed: got %q (len %d), want U+00E9 (len 2)",
			result, len(result))
	}
}

func TestStripHTML_EdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{"unclosed tag", "<div>hello", "hello"},
		{"only opening bracket", "hello < world", "hello < world"},
		{"only closing bracket", "hello > world", "hello > world"},
		{"empty tags", "<><>", "<><>"},
		{"attributes", `<a href="http://example.com">link</a>`, "link"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := stripHTML(tt.input)
			if result != tt.expect {
				t.Errorf("stripHTML(%q) = %q, want %q", tt.input, result, tt.expect)
			}
		})
	}
}

func TestMaxInputLength(t *testing.T) {
	if MaxInputLength <= 0 {
		t.Errorf("MaxInputLength = %d, want > 0", MaxInputLength)
	}
	if MaxInputLength < 1000 {
		t.Errorf("MaxInputLength = %d, seems too small (min reasonable: 1000)", MaxInputLength)
	}
}

func TestDetectZeroWidthChars(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"clean text", "Hello, world!", false},
		{"with newlines", "Hello\nWorld", false},
		{"with tabs", "Hello\tWorld", false},
		{"with carriage return", "Hello\rWorld", false},
		{"zero-width space", "Hello\u200BWorld", true},
		{"zero-width non-joiner", "Test\u200CTest", true},
		{"zero-width joiner", "Test\u200DTest", true},
		{"BOM", "\uFEFFHello", true},
		{"soft hyphen", "test\u00ADword", false},
		{"empty string", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := detectZeroWidthChars(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("detectZeroWidthChars(%q): got err=%v, wantErr=%v", tt.name, err, tt.wantErr)
			}
		})
	}
}
