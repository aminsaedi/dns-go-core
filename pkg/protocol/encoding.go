package protocol

import (
	"encoding/base32"
	"errors"
	"strings"
)

var (
	// ErrInvalidBase32 is returned when base32 decoding fails
	ErrInvalidBase32 = errors.New("invalid base32 encoding")

	// ErrInvalidEncoding is returned when the encoding is malformed
	ErrInvalidEncoding = errors.New("invalid encoding")
)

// Base32 encoder without padding (RFC 4648)
var base32Encoder = base32.StdEncoding.WithPadding(base32.NoPadding)

// EncodeData encodes binary data for transmission in DNS queries.
// The encoding process:
// 1. Base32 encode the data (no padding)
// 2. Insert inline dots every 57 characters
// 3. Add domain suffix
//
// Returns the encoded domain name (without the final domain suffix).
func EncodeData(data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}

	// Step 1: Base32 encode (no padding)
	encoded := base32Encoder.EncodeToString(data)

	// Step 2: Insert inline dots every 57 characters
	dotified, err := Dotify([]byte(encoded))
	if err != nil {
		return "", err
	}

	return string(dotified), nil
}

// DecodeData decodes data from a DNS domain name.
// The decoding process:
// 1. Remove inline dots (undotify)
// 2. Base32 decode
//
// Returns the decoded binary data.
func DecodeData(encodedDomain string) ([]byte, error) {
	if len(encodedDomain) == 0 {
		return []byte{}, nil
	}

	// Step 1: Remove inline dots
	undotified := UndotifyString(encodedDomain)

	// Step 2: Base32 decode
	decoded, err := base32Encoder.DecodeString(undotified)
	if err != nil {
		return nil, errors.Join(ErrInvalidBase32, err)
	}

	return decoded, nil
}

// EncodeToDNSName encodes binary data and appends the domain suffix.
// Example: data → base32 → dotified → "dotified.example.com"
func EncodeToDNSName(data []byte, domainSuffix string) (string, error) {
	encoded, err := EncodeData(data)
	if err != nil {
		return "", err
	}

	if len(encoded) == 0 {
		return domainSuffix, nil
	}

	return encoded + "." + domainSuffix, nil
}

// DecodeFromDNSName extracts and decodes data from a DNS query name.
// It removes the domain suffix and decodes the remaining data.
func DecodeFromDNSName(queryName, domainSuffix string) ([]byte, error) {
	// Remove trailing dot if present
	queryName = strings.TrimSuffix(queryName, ".")

	// Remove domain suffix
	if !strings.HasSuffix(queryName, domainSuffix) {
		return nil, ErrInvalidEncoding
	}

	// Extract the encoded portion (everything before the domain suffix)
	encodedPortion := strings.TrimSuffix(queryName, "."+domainSuffix)

	// If the query is just the domain suffix, return empty data
	if encodedPortion == "" || encodedPortion == domainSuffix {
		return []byte{}, nil
	}

	return DecodeData(encodedPortion)
}

// CalculateEncodedLength calculates the length of the encoded domain name
// (without domain suffix) for a given data length. Useful for pre-allocating buffers.
func CalculateEncodedLength(dataLen int) int {
	if dataLen == 0 {
		return 0
	}

	// Base32 encoding: 8 bytes of output for every 5 bytes of input
	// With no padding, we need to calculate the exact length
	base32Len := (dataLen*8 + 4) / 5

	// Add inline dots
	return CalculateDotifiedLength(base32Len)
}

// MaxDataLengthForDNSName calculates the maximum data length that can be
// encoded in a DNS name. This accounts for DNS wire-format overhead where
// each label has a 1-byte length prefix.
//
// DNS names have a maximum of 255 **wire-format octets** (not characters).
// Wire format: [len1][label1][len2][label2]...[0]
// For example: "abc.example.com" -> \x03abc\x07example\x03com\x00
func MaxDataLengthForDNSName(maxDNSWireLen int, domainSuffixLen int) int {
	// Calculate wire-format length of domain suffix
	// Each dot in suffix means a new label, each label needs 1 byte prefix
	// Plus 1 byte for null terminator at the end
	domainSuffixWireLen := domainSuffixLen + 1 // chars + null terminator
	// Count dots in domain suffix to add label length bytes
	// For "tunnel.test.com" (2 dots, 3 labels): 15 + 3 + 1 = 19 wire bytes
	// But we're given just the length, so estimate: add ~20% for typical domains
	// More accurate: assume average of 1 dot per 6 chars
	estimatedLabels := (domainSuffixLen / 6) + 1
	domainSuffixWireLen += estimatedLabels

	// Let's be conservative: account for domain suffix + separator (1 byte for length)
	availableWireLen := maxDNSWireLen - domainSuffixWireLen - 1 // -1 for the separator label prefix

	if availableWireLen <= 0 {
		return 0
	}

	// For encoded data with dots every 57 characters (InlineDotsInterval):
	// - N characters of base32 data
	// - (N-1)/57 dots (labels created by inline dots)
	// - ((N-1)/57 + 1) label length prefixes in wire format
	//
	// Wire length for encoded data = N + ((N-1)/57 + 1) = N + (N-1)/57 + 1
	// Simplify: wire_len ≈ N * (1 + 1/57) + 1 ≈ N * 58/57 + 1
	//
	// Solving for N: N ≈ (wire_len - 1) * 57/58
	effectiveBase32Len := ((availableWireLen - 1) * InlineDotsInterval) / (InlineDotsInterval + 1)

	if effectiveBase32Len <= 0 {
		return 0
	}

	// Base32 decoding: 5 bytes of output for every 8 bytes of input
	return (effectiveBase32Len * 5) / 8
}
