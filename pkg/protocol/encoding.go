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
// encoded in a DNS name of the given length (including domain suffix).
//
// DNS names have a maximum length of 255 characters.
func MaxDataLengthForDNSName(maxDNSLen int, domainSuffixLen int) int {
	// Account for domain suffix and the dot separator
	if domainSuffixLen > 0 {
		maxDNSLen -= (domainSuffixLen + 1)
	}

	if maxDNSLen <= 0 {
		return 0
	}

	// Remove dots: every 58 characters includes 1 dot
	// So effective characters = maxDNSLen - (maxDNSLen / 58)
	effectiveLen := maxDNSLen - ((maxDNSLen - 1) / 58)

	// Base32 decoding: 5 bytes of output for every 8 bytes of input
	return (effectiveLen * 5) / 8
}
