package adf

import (
	"encoding/binary"
	"unicode/utf8"
)

const (
	longSize     = 4
	longsInBlock = BlockSize / longSize
)

// Block provides utilities for working with ADF blocks
// All multi-byte values are big-endian (Motorola 68000 format)

// GetLong reads a 32-bit big-endian value from a block at the given long index
// Negative indices count from the end of the block
func GetLong(block []byte, index int) uint32 {
	if index < 0 {
		index = longsInBlock + index
	}
	offset := index * longSize
	return binary.BigEndian.Uint32(block[offset : offset+longSize])
}

// PutLong writes a 32-bit big-endian value to a block at the given long index
// Negative indices count from the end of the block
func PutLong(block []byte, index int, value uint32) {
	if index < 0 {
		index = longsInBlock + index
	}
	offset := index * longSize
	binary.BigEndian.PutUint32(block[offset:offset+longSize], value)
}

// EncodeLatin1 converts a valid UTF-8 string into ISO-8859-1 (Amiga Latin-1) bytes.
// Returns false if s contains invalid UTF-8 or runes outside U+0000..U+00FF.
func EncodeLatin1(s string) ([]byte, bool) {
	if !utf8.ValidString(s) {
		return nil, false
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, false
		}
		out = append(out, byte(r))
	}
	return out, true
}

// PutBStr writes a BCPL-style string (length byte + Amiga Latin-1 string data)
// at the given long index with a maximum length
func PutBStr(block []byte, index int, maxLen int, s string) {
	if index < 0 {
		index = longsInBlock + index
	}
	offset := index * longSize

	b, ok := EncodeLatin1(s)
	if !ok {
		b = make([]byte, 0, len(s))
		for _, r := range s {
			if r <= 0xFF && r != utf8.RuneError {
				b = append(b, byte(r))
			} else {
				b = append(b, '?')
			}
		}
	}

	if len(b) > maxLen {
		b = b[:maxLen]
	}

	block[offset] = byte(len(b))
	copy(block[offset+1:], b)
	end := min(offset+1+maxLen, len(block))
	if offset+1+len(b) < end {
		clear(block[offset+1+len(b) : end])
	}
}
