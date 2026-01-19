package protocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestDotify(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected []byte
		wantErr  bool
	}{
		{
			name:     "empty input",
			input:    []byte{},
			expected: []byte{},
			wantErr:  false,
		},
		{
			name:     "input less than 57 chars",
			input:    []byte("hello"),
			expected: []byte("hello"),
			wantErr:  false,
		},
		{
			name:     "exactly 57 chars",
			input:    []byte(strings.Repeat("A", 57)),
			expected: []byte(strings.Repeat("A", 57)),
			wantErr:  false,
		},
		{
			name:     "58 chars (one more than interval)",
			input:    []byte(strings.Repeat("A", 57) + "B"),
			expected: []byte(strings.Repeat("A", 57) + ".B"),
			wantErr:  false,
		},
		{
			name:     "114 chars (exactly 2x interval)",
			input:    []byte(strings.Repeat("A", 57) + strings.Repeat("B", 57)),
			expected: []byte(strings.Repeat("A", 57) + "." + strings.Repeat("B", 57)),
			wantErr:  false,
		},
		{
			name:     "115 chars",
			input:    []byte(strings.Repeat("A", 57) + strings.Repeat("B", 57) + "C"),
			expected: []byte(strings.Repeat("A", 57) + "." + strings.Repeat("B", 57) + ".C"),
			wantErr:  false,
		},
		{
			name:     "171 chars (3x interval)",
			input:    []byte(strings.Repeat("A", 57) + strings.Repeat("B", 57) + strings.Repeat("C", 57)),
			expected: []byte(strings.Repeat("A", 57) + "." + strings.Repeat("B", 57) + "." + strings.Repeat("C", 57)),
			wantErr:  false,
		},
		{
			name:     "200 chars",
			input:    []byte(strings.Repeat("X", 200)),
			expected: []byte(strings.Repeat("X", 57) + "." + strings.Repeat("X", 57) + "." + strings.Repeat("X", 57) + "." + strings.Repeat("X", 29)),
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Dotify(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("Dotify() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !bytes.Equal(result, tt.expected) {
				t.Errorf("Dotify() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestUndotify(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected []byte
	}{
		{
			name:     "empty input",
			input:    []byte{},
			expected: []byte{},
		},
		{
			name:     "no dots",
			input:    []byte("hello"),
			expected: []byte("hello"),
		},
		{
			name:     "single dot",
			input:    []byte("hel.lo"),
			expected: []byte("hello"),
		},
		{
			name:     "multiple dots",
			input:    []byte("h.e.l.l.o"),
			expected: []byte("hello"),
		},
		{
			name:     "dot at start",
			input:    []byte(".hello"),
			expected: []byte("hello"),
		},
		{
			name:     "dot at end",
			input:    []byte("hello."),
			expected: []byte("hello"),
		},
		{
			name:     "consecutive dots",
			input:    []byte("hel..lo"),
			expected: []byte("hello"),
		},
		{
			name:     "typical dotified string",
			input:    []byte(strings.Repeat("A", 57) + "." + strings.Repeat("B", 57)),
			expected: []byte(strings.Repeat("A", 57) + strings.Repeat("B", 57)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Undotify(tt.input)
			if !bytes.Equal(result, tt.expected) {
				t.Errorf("Undotify() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestDotifyUndotifyRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "empty", input: []byte{}},
		{name: "short", input: []byte("hello world")},
		{name: "exactly 57", input: []byte(strings.Repeat("A", 57))},
		{name: "58 chars", input: []byte(strings.Repeat("A", 58))},
		{name: "114 chars", input: []byte(strings.Repeat("A", 114))},
		{name: "200 chars", input: []byte(strings.Repeat("test", 50))},
		{name: "binary data", input: []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dotified, err := Dotify(tt.input)
			if err != nil {
				t.Fatalf("Dotify() error = %v", err)
			}

			undotified := Undotify(dotified)
			if !bytes.Equal(undotified, tt.input) {
				t.Errorf("Round trip failed: got %q, want %q", undotified, tt.input)
			}
		})
	}
}

func TestCalculateDotifiedLength(t *testing.T) {
	tests := []struct {
		name     string
		length   int
		expected int
	}{
		{name: "zero", length: 0, expected: 0},
		{name: "less than interval", length: 56, expected: 56},
		{name: "exactly interval", length: 57, expected: 57},
		{name: "one more than interval", length: 58, expected: 59},
		{name: "2x interval", length: 114, expected: 115},
		{name: "3x interval", length: 171, expected: 173},
		{name: "200 chars", length: 200, expected: 203},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CalculateDotifiedLength(tt.length)
			if result != tt.expected {
				t.Errorf("CalculateDotifiedLength(%d) = %d, want %d", tt.length, result, tt.expected)
			}

			// Verify by actually dotifying
			if tt.length > 0 {
				input := make([]byte, tt.length)
				dotified, err := Dotify(input)
				if err != nil {
					t.Fatalf("Dotify() error = %v", err)
				}
				if len(dotified) != tt.expected {
					t.Errorf("Actual dotified length = %d, calculated = %d", len(dotified), tt.expected)
				}
			}
		})
	}
}

func TestDotifyInPlace(t *testing.T) {
	tests := []struct {
		name     string
		bufSize  int
		length   int
		expected string
		wantErr  bool
	}{
		{
			name:     "empty",
			bufSize:  10,
			length:   0,
			expected: "",
			wantErr:  false,
		},
		{
			name:     "simple",
			bufSize:  10,
			length:   5,
			expected: "AAAAA",
			wantErr:  false,
		},
		{
			name:     "with dot",
			bufSize:  100,
			length:   58,
			expected: strings.Repeat("A", 57) + ".B",
			wantErr:  false,
		},
		{
			name:     "buffer too small",
			bufSize:  10,
			length:   100,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := make([]byte, tt.bufSize)
			if tt.length > 0 && tt.length <= len(buf) {
				for i := 0; i < tt.length; i++ {
					if i < 57 {
						buf[i] = 'A'
					} else {
						buf[i] = 'B'
					}
				}
			}

			newLen, err := DotifyInPlace(buf, tt.length)
			if (err != nil) != tt.wantErr {
				t.Errorf("DotifyInPlace() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if !tt.wantErr && string(buf[:newLen]) != tt.expected {
				t.Errorf("DotifyInPlace() = %q, want %q", string(buf[:newLen]), tt.expected)
			}
		})
	}
}

func TestUndotifyString(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: ""},
		{name: "no dots", input: "hello", expected: "hello"},
		{name: "single dot", input: "hel.lo", expected: "hello"},
		{name: "multiple dots", input: "h.e.l.l.o", expected: "hello"},
		{name: "dotified domain", input: strings.Repeat("A", 57) + "." + strings.Repeat("B", 57) + ".example.com", expected: strings.Repeat("A", 57) + strings.Repeat("B", 57) + "examplecom"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := UndotifyString(tt.input)
			if result != tt.expected {
				t.Errorf("UndotifyString() = %q, want %q", result, tt.expected)
			}
		})
	}
}

// Benchmarks
func BenchmarkDotify(b *testing.B) {
	data := []byte(strings.Repeat("A", 200))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Dotify(data)
	}
}

func BenchmarkUndotify(b *testing.B) {
	data := []byte(strings.Repeat("A", 57) + "." + strings.Repeat("B", 57) + "." + strings.Repeat("C", 57))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Undotify(data)
	}
}

func BenchmarkDotifyInPlace(b *testing.B) {
	buf := make([]byte, 300)
	for i := 0; i < 200; i++ {
		buf[i] = 'A'
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DotifyInPlace(buf, 200)
	}
}
