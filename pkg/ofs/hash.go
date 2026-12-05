package ofs

import (
	"github.com/sphair/gadf/pkg/adf"
)

// HashTableSize is the number of entries in the hash table: (512/4) - 56 = 72
const HashTableSize = 72

// ofsUpperByte folds ASCII 'a'..'z' to 'A'..'Z' per AmigaDOS OFS (DOS\0, non-INTL).
func ofsUpperByte(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - ('a' - 'A')
	}
	return b
}

// amigaBytes returns the single-byte ISO-8859-1 representation written to OFS blocks.
func amigaBytes(s string) []byte {
	if b, ok := adf.EncodeLatin1(s); ok {
		return b
	}
	return []byte(s)
}

// HashName implements AmigaDOS OFS (DOS\0) filename hashing.
// Hashes single-byte Latin-1 characters with ASCII-only case folding,
// returning an index into the directory hash table (0-71).
func HashName(name string) int {
	b := amigaBytes(name)
	h := len(b)

	for _, c := range b {
		h = h * 13
		h = h + int(ofsUpperByte(c))
		h = h & 0x7FF
	}

	return h % HashTableSize
}
