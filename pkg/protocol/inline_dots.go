package protocol

import (
	"errors"
	"strings"
)

var (
	// ErrBufferTooSmall is returned when the buffer is too small to hold the dotified string
	ErrBufferTooSmall = errors.New("buffer too small for dotification")
)

// Dotify inserts dots every 57 characters in the input string for DNS label compliance.
// DNS labels have a maximum length of 63 characters, so inserting dots at 57-char intervals
// ensures we stay within the limit.
//
// The function works in-place when possible, modifying the input buffer and returning
// the dotified portion. If the input is a string, it returns a new string.
//
// Example: "A"*57 + "B"*57 becomes "A"*57 + "." + "B"*57
func Dotify(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return []byte{}, nil
	}

	// Calculate how many dots we need to insert
	// We insert a dot after every 57 characters (if there are more characters after)
	dots := 0
	if len(data) > InlineDotsInterval {
		// For 58 chars: 1 dot, for 114 chars: 1 dot, for 115 chars: 2 dots
		dots = (len(data) - 1) / InlineDotsInterval
	}

	// If no dots needed, return a copy of the input
	if dots == 0 {
		result := make([]byte, len(data))
		copy(result, data)
		return result, nil
	}

	newLen := len(data) + dots
	result := make([]byte, newLen)

	srcIdx := 0
	dstIdx := 0

	// Copy data and insert dots
	for srcIdx < len(data) {
		// Copy the character
		result[dstIdx] = data[srcIdx]
		srcIdx++
		dstIdx++

		// Insert a dot after every 57 characters (but not at the end)
		if srcIdx%InlineDotsInterval == 0 && srcIdx < len(data) {
			result[dstIdx] = '.'
			dstIdx++
		}
	}

	return result, nil
}

// DotifyInPlace dotifies a byte slice in place, expanding it to accommodate dots.
// The caller must ensure the buffer has enough capacity (len + len/57 bytes).
// Returns the new length or an error if the buffer is too small.
func DotifyInPlace(buf []byte, length int) (int, error) {
	if length == 0 {
		return 0, nil
	}

	if length > len(buf) {
		return 0, ErrBufferTooSmall
	}

	dots := 0
	if length > InlineDotsInterval {
		dots = (length - 1) / InlineDotsInterval
	}

	if dots == 0 {
		return length, nil
	}

	newLen := length + dots

	if newLen > cap(buf) {
		return 0, ErrBufferTooSmall
	}

	// Work backwards to avoid overwriting data
	srcIdx := length - 1
	dstIdx := newLen - 1

	for srcIdx >= 0 {
		// Copy the character
		buf[dstIdx] = buf[srcIdx]
		dstIdx--
		srcIdx--

		// Insert a dot after every 57 characters (but not at the start)
		if (srcIdx+1)%InlineDotsInterval == 0 && srcIdx >= 0 {
			buf[dstIdx] = '.'
			dstIdx--
		}
	}

	return newLen, nil
}

// Undotify removes all dots from the input data.
// This is the reverse operation of Dotify.
//
// The function works in-place, modifying the input buffer and returning
// the undotified portion.
func Undotify(data []byte) []byte {
	if len(data) == 0 {
		return []byte{}
	}

	writer := 0
	for reader := 0; reader < len(data); reader++ {
		if data[reader] != '.' {
			data[writer] = data[reader]
			writer++
		}
	}

	return data[:writer]
}

// UndotifyString removes all dots from a string and returns a new string.
func UndotifyString(s string) string {
	if len(s) == 0 {
		return ""
	}
	return strings.ReplaceAll(s, ".", "")
}

// CalculateDotifiedLength calculates the length after dotification without
// actually performing the dotification. Useful for pre-allocating buffers.
func CalculateDotifiedLength(length int) int {
	if length == 0 {
		return 0
	}
	if length <= InlineDotsInterval {
		return length
	}
	dots := (length - 1) / InlineDotsInterval
	return length + dots
}
