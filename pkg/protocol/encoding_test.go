package protocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestEncodeData(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected string
		wantErr  bool
	}{
		{
			name:     "empty input",
			input:    []byte{},
			expected: "",
			wantErr:  false,
		},
		{
			name:     "simple data",
			input:    []byte("hello"),
			expected: "NBSWY3DP",
			wantErr:  false,
		},
		{
			name:     "longer data (no dots needed)",
			input:    []byte("hello world"),
			expected: "NBSWY3DPEB3W64TMMQ",
			wantErr:  false,
		},
		{
			name: "data requiring dots",
			// This will create more than 57 base32 chars
			input:    []byte(strings.Repeat("A", 40)),
			expected: "", // Will be computed
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := EncodeData(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("EncodeData() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if tt.expected != "" && result != tt.expected {
				t.Errorf("EncodeData() = %q, want %q", result, tt.expected)
			}

			// For cases where we don't specify expected, just verify round-trip
			if tt.expected == "" && !tt.wantErr {
				decoded, err := DecodeData(result)
				if err != nil {
					t.Errorf("DecodeData() error = %v", err)
				}
				if !bytes.Equal(decoded, tt.input) {
					t.Errorf("Round trip failed: got %v, want %v", decoded, tt.input)
				}
			}
		})
	}
}

func TestDecodeData(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []byte
		wantErr  bool
	}{
		{
			name:     "empty input",
			input:    "",
			expected: []byte{},
			wantErr:  false,
		},
		{
			name:     "simple data",
			input:    "NBSWY3DP",
			expected: []byte("hello"),
			wantErr:  false,
		},
		{
			name:     "data with dots",
			input:    "NBSWY3DPEB3W64TMMQ",
			expected: []byte("hello world"),
			wantErr:  false,
		},
		{
			name:     "data with inline dots",
			input:    strings.Repeat("A", 57) + "." + "AAAA",
			expected: nil, // Will decode to something
			wantErr:  false,
		},
		{
			name:     "invalid base32",
			input:    "!!!invalid!!!",
			expected: nil,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := DecodeData(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeData() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if tt.expected != nil && !bytes.Equal(result, tt.expected) {
				t.Errorf("DecodeData() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "empty", input: []byte{}},
		{name: "short", input: []byte("hello")},
		{name: "medium", input: []byte("hello world, this is a test")},
		{name: "long", input: []byte(strings.Repeat("test data ", 20))},
		{name: "binary data", input: []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE, 0xFD}},
		{name: "all zeros", input: bytes.Repeat([]byte{0x00}, 100)},
		{name: "all ones", input: bytes.Repeat([]byte{0xFF}, 100)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded, err := EncodeData(tt.input)
			if err != nil {
				t.Fatalf("EncodeData() error = %v", err)
			}

			decoded, err := DecodeData(encoded)
			if err != nil {
				t.Fatalf("DecodeData() error = %v", err)
			}

			if !bytes.Equal(decoded, tt.input) {
				t.Errorf("Round trip failed:\ninput:  %v\ndecoded: %v", tt.input, decoded)
			}
		})
	}
}

func TestEncodeToDNSName(t *testing.T) {
	tests := []struct {
		name         string
		data         []byte
		domainSuffix string
		wantErr      bool
	}{
		{
			name:         "empty data",
			data:         []byte{},
			domainSuffix: "example.com",
			wantErr:      false,
		},
		{
			name:         "simple data",
			data:         []byte("hello"),
			domainSuffix: "example.com",
			wantErr:      false,
		},
		{
			name:         "longer data",
			data:         []byte(strings.Repeat("test", 10)),
			domainSuffix: "tunnel.example.com",
			wantErr:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := EncodeToDNSName(tt.data, tt.domainSuffix)
			if (err != nil) != tt.wantErr {
				t.Errorf("EncodeToDNSName() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if !tt.wantErr {
				// Verify it ends with domain suffix
				if len(tt.data) > 0 {
					if !strings.HasSuffix(result, "."+tt.domainSuffix) {
						t.Errorf("EncodeToDNSName() = %q, should end with .%s", result, tt.domainSuffix)
					}
				} else {
					if result != tt.domainSuffix {
						t.Errorf("EncodeToDNSName() = %q, want %q for empty data", result, tt.domainSuffix)
					}
				}

				// Verify DNS name length is within limits
				if len(result) > MaxDNSNameLength {
					t.Errorf("EncodeToDNSName() length %d exceeds max %d", len(result), MaxDNSNameLength)
				}
			}
		})
	}
}

func TestDecodeFromDNSName(t *testing.T) {
	tests := []struct {
		name         string
		queryName    string
		domainSuffix string
		expected     []byte
		wantErr      bool
	}{
		{
			name:         "just domain suffix",
			queryName:    "example.com",
			domainSuffix: "example.com",
			expected:     []byte{},
			wantErr:      false,
		},
		{
			name:         "simple encoded data",
			queryName:    "NBSWY3DP.example.com",
			domainSuffix: "example.com",
			expected:     []byte("hello"),
			wantErr:      false,
		},
		{
			name:         "with trailing dot",
			queryName:    "NBSWY3DP.example.com.",
			domainSuffix: "example.com",
			expected:     []byte("hello"),
			wantErr:      false,
		},
		{
			name:         "wrong domain suffix",
			queryName:    "NBSWY3DP.wrongdomain.com",
			domainSuffix: "example.com",
			expected:     nil,
			wantErr:      true,
		},
		{
			name:         "invalid encoding",
			queryName:    "!!!.example.com",
			domainSuffix: "example.com",
			expected:     nil,
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := DecodeFromDNSName(tt.queryName, tt.domainSuffix)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeFromDNSName() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if tt.expected != nil && !bytes.Equal(result, tt.expected) {
				t.Errorf("DecodeFromDNSName() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestEncodeToDNSNameAndDecode(t *testing.T) {
	domainSuffix := "tunnel.example.com"

	tests := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: []byte{}},
		{name: "small", data: []byte("test")},
		{name: "medium", data: []byte(strings.Repeat("data", 20))},
		{name: "binary", data: []byte{0x00, 0xFF, 0x01, 0xFE, 0x02, 0xFD}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Encode
			dnsName, err := EncodeToDNSName(tt.data, domainSuffix)
			if err != nil {
				t.Fatalf("EncodeToDNSName() error = %v", err)
			}

			// Decode
			decoded, err := DecodeFromDNSName(dnsName, domainSuffix)
			if err != nil {
				t.Fatalf("DecodeFromDNSName() error = %v", err)
			}

			// Verify
			if !bytes.Equal(decoded, tt.data) {
				t.Errorf("Round trip failed:\ninput:  %v\ndecoded: %v", tt.data, decoded)
			}
		})
	}
}

func TestCalculateEncodedLength(t *testing.T) {
	tests := []struct {
		name    string
		dataLen int
	}{
		{name: "zero", dataLen: 0},
		{name: "small", dataLen: 10},
		{name: "medium", dataLen: 50},
		{name: "large", dataLen: 200},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calculated := CalculateEncodedLength(tt.dataLen)

			// Verify by actually encoding
			if tt.dataLen > 0 {
				data := make([]byte, tt.dataLen)
				encoded, err := EncodeData(data)
				if err != nil {
					t.Fatalf("EncodeData() error = %v", err)
				}

				if len(encoded) != calculated {
					t.Errorf("CalculateEncodedLength(%d) = %d, actual = %d", tt.dataLen, calculated, len(encoded))
				}
			} else if calculated != 0 {
				t.Errorf("CalculateEncodedLength(0) = %d, want 0", calculated)
			}
		})
	}
}

func TestMaxDataLengthForDNSName(t *testing.T) {
	tests := []struct {
		name             string
		maxDNSLen        int
		domainSuffixLen  int
		expectedMin      int // Minimum expected value (approximate)
	}{
		{
			name:             "standard DNS name",
			maxDNSLen:        255,
			domainSuffixLen:  15, // e.g., "tunnel.test.com"
			expectedMin:      100, // Should be able to encode at least 100 bytes
		},
		{
			name:             "short domain",
			maxDNSLen:        255,
			domainSuffixLen:  8, // e.g., "test.com"
			expectedMin:      120,
		},
		{
			name:             "no domain suffix",
			maxDNSLen:        255,
			domainSuffixLen:  0,
			expectedMin:      130,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxLen := MaxDataLengthForDNSName(tt.maxDNSLen, tt.domainSuffixLen)
			if maxLen < tt.expectedMin {
				t.Errorf("MaxDataLengthForDNSName() = %d, expected at least %d", maxLen, tt.expectedMin)
			}

			// Verify we can actually encode this amount
			if maxLen > 0 {
				data := make([]byte, maxLen)
				domainSuffix := strings.Repeat("x", tt.domainSuffixLen)
				dnsName, err := EncodeToDNSName(data, domainSuffix)
				if err != nil {
					t.Fatalf("EncodeToDNSName() error = %v", err)
				}

				if len(dnsName) > tt.maxDNSLen {
					t.Errorf("Encoded DNS name length %d exceeds max %d", len(dnsName), tt.maxDNSLen)
				}
			}
		})
	}
}

// Benchmarks
func BenchmarkEncodeData(b *testing.B) {
	data := []byte(strings.Repeat("test data ", 10))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = EncodeData(data)
	}
}

func BenchmarkDecodeData(b *testing.B) {
	data := []byte(strings.Repeat("test data ", 10))
	encoded, _ := EncodeData(data)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DecodeData(encoded)
	}
}

func BenchmarkEncodeToDNSName(b *testing.B) {
	data := []byte(strings.Repeat("test data ", 10))
	domainSuffix := "tunnel.example.com"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = EncodeToDNSName(data, domainSuffix)
	}
}

func BenchmarkDecodeFromDNSName(b *testing.B) {
	data := []byte(strings.Repeat("test data ", 10))
	domainSuffix := "tunnel.example.com"
	dnsName, _ := EncodeToDNSName(data, domainSuffix)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DecodeFromDNSName(dnsName, domainSuffix)
	}
}
