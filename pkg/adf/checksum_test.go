package adf

import (
	"testing"
)

func TestCalculateChecksum(t *testing.T) {
	block := make([]byte, BlockSize)

	for i := range BlockSize / 4 {
		PutLong(block, i, uint32(i))
	}

	checksum := CalculateChecksum(block, OffsetChecksum)
	PutLong(block, OffsetChecksum, checksum)

	var sum uint32 = 0
	for i := range BlockSize / 4 {
		sum += GetLong(block, i)
	}
	if sum != 0 {
		t.Errorf("Checksum verification failed: sum = 0x%X, want 0", sum)
	}
}

func TestSetBlockChecksum(t *testing.T) {
	block := make([]byte, BlockSize)

	for i := range BlockSize / 4 {
		PutLong(block, i, uint32(i*0x11111111))
	}

	SetBlockChecksum(block, OffsetChecksum)

	expected := CalculateChecksum(block, OffsetChecksum)
	got := GetLong(block, OffsetChecksum)
	if got != expected {
		t.Errorf("SetBlockChecksum: got 0x%X, recalculated 0x%X", got, expected)
	}
}

func TestCalculateBootChecksum(t *testing.T) {
	bootblock := make([]byte, BlockSize*2)

	PutLong(bootblock, BootOffsetDOSType, DOSTypeOFS)
	PutLong(bootblock, BootOffsetRootPtr, RootBlock)

	SetBootChecksum(bootblock)

	checksum := CalculateBootChecksum(bootblock)
	got := GetLong(bootblock, BootOffsetChecksum)
	if got != checksum {
		t.Errorf("Boot checksum mismatch: stored 0x%X, calculated 0x%X", got, checksum)
	}
}

func TestBootChecksumKnownValue(t *testing.T) {
	bootblock := make([]byte, BlockSize*2)

	PutLong(bootblock, BootOffsetDOSType, 0x444F5300)
	PutLong(bootblock, BootOffsetRootPtr, RootBlock)

	bootCode := []byte{
		0x43, 0xFA, 0x00, 0x18, // lea dos(pc),a1
		0x4E, 0xAE, 0xFF, 0xA0, // jsr FindResident
		0x4A, 0x80, // tst.l d0
		0x67, 0x0A, // beq.b error
		0x20, 0x40, // move.l d0,a0
		0x20, 0x68, 0x00, 0x16, // move.l 22(a0),a0
		0x70, 0x00, // moveq #0,d0
		0x4E, 0x75, // rts
		0x70, 0xFF, // moveq #-1,d0
		0x4E, 0x75, // rts
		0x64, 0x6F, 0x73, 0x2E, 0x6C, 0x69, 0x62, 0x72, 0x61, 0x72, 0x79, 0x00, // "dos.library"
	}
	copy(bootblock[BootCodeOffset:], bootCode)

	SetBootChecksum(bootblock)

	// Exact OFS bootblock checksum for DOS\0 + root=880 + KS 1.3 38-byte bootcode
	const wantChecksum uint32 = 0xD2A50F19
	checksum := GetLong(bootblock, BootOffsetChecksum)
	if checksum != wantChecksum {
		t.Errorf("Boot checksum = 0x%08X, want 0x%08X", checksum, wantChecksum)
	}

	// Verify full 256-long ones'-complement sum equals 0xFFFFFFFF (Kickstart ROM check)
	var romSum uint32
	for i := range BootBlockSize / 4 {
		next := romSum + GetLong(bootblock, i)
		if next < romSum {
			next++
		}
		romSum = next
	}
	if romSum != 0xFFFFFFFF {
		t.Errorf("Kickstart ROM checksum check failed: ones'-complement sum = 0x%08X, want 0xFFFFFFFF", romSum)
	}

	SetBootChecksum(bootblock)
	checksum2 := GetLong(bootblock, BootOffsetChecksum)
	if checksum != checksum2 {
		t.Errorf("Boot checksum not stable: first 0x%X, second 0x%X", checksum, checksum2)
	}
}

func TestSetBlockChecksumNegativeIndex(t *testing.T) {
	block := make([]byte, BlockSize)
	for i := range BlockSize / 4 {
		PutLong(block, i, uint32(i+1))
	}

	SetBlockChecksum(block, -1)

	var sum uint32
	for i := range BlockSize / 4 {
		sum += GetLong(block, i)
	}
	if sum != 0 {
		t.Errorf("Checksum with negative index failed: sum = 0x%X, want 0", sum)
	}
}
