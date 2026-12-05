package ofs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sphair/gadf/pkg/adf"
)

func TestGetOrCreateDirCreatesHierarchy(t *testing.T) {
	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	dir, err := b.getOrCreateDir("foo\\bar/baz")
	if err != nil {
		t.Fatalf("getOrCreateDir failed: %v", err)
	}
	if dir == nil {
		t.Fatal("getOrCreateDir returned nil directory")
	}
	if dir.Name != "baz" {
		t.Fatalf("leaf directory name = %s, want baz", dir.Name)
	}

	top, ok := b.directories["foo"]
	if !ok {
		t.Fatalf("expected top-level directory foo to exist")
	}
	if top.Parent != uint32(adf.RootBlock) {
		t.Fatalf("top directory should be rooted at %d, got %d", adf.RootBlock, top.Parent)
	}

	parent, ok := b.directories["foo/bar"]
	if !ok {
		t.Fatalf("expected intermediate directory foo/bar to exist")
	}
	if parent.Parent != top.BlockNum {
		t.Fatalf("intermediate parent block = %d, want %d", parent.Parent, top.BlockNum)
	}
	if dir.Parent != parent.BlockNum {
		t.Fatalf("child parent block = %d, want %d", dir.Parent, parent.BlockNum)
	}

	// Verify parent directory blocks were actually updated on disk
	topBlock := readDiskBlock(t, b.disk, top.BlockNum)
	if got := adf.GetLong(topBlock, adf.OffsetHashTable+HashName("bar")); got != parent.BlockNum {
		t.Fatalf("on-disk foo hash entry for bar = %d, want %d", got, parent.BlockNum)
	}
	if got := adf.GetLong(topBlock, adf.OffsetChecksum); got != adf.CalculateChecksum(topBlock, adf.OffsetChecksum) {
		t.Fatalf("on-disk foo checksum mismatch")
	}

	parentBlock := readDiskBlock(t, b.disk, parent.BlockNum)
	if got := adf.GetLong(parentBlock, adf.OffsetHashTable+HashName("baz")); got != dir.BlockNum {
		t.Fatalf("on-disk foo/bar hash entry for baz = %d, want %d", got, dir.BlockNum)
	}
	if got := adf.GetLong(parentBlock, adf.OffsetChecksum); got != adf.CalculateChecksum(parentBlock, adf.OffsetChecksum) {
		t.Fatalf("on-disk foo/bar checksum mismatch")
	}
}

func TestSubdirectoryPersistedAfterEarlierSiblingFile(t *testing.T) {
	tmpDir := t.TempDir()
	source := filepath.Join(tmpDir, "data")
	if err := os.MkdirAll(filepath.Join(source, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(source, "a.txt"), []byte("first"), 0o644); err != nil {
		t.Fatalf("write a.txt failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(source, "sub", "nested.txt"), []byte("nested"), 0o644); err != nil {
		t.Fatalf("write nested.txt failed: %v", err)
	}

	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if _, err := b.AddDirectory(source, "data", false); err != nil {
		t.Fatalf("AddDirectory failed: %v", err)
	}
	if err := b.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	dataDir := b.directories["data"]
	subDir := b.directories["data/sub"]
	if dataDir == nil || subDir == nil {
		t.Fatalf("expected data and data/sub directories to exist")
	}

	if !hashChainContainsBlock(t, b.disk, dataDir.BlockNum, HashName("sub"), subDir.BlockNum) {
		t.Fatalf("on-disk data directory does not link to sub block %d", subDir.BlockNum)
	}
}

func TestAddDirectoryPreservesStructure(t *testing.T) {
	tmpDir := t.TempDir()
	source := filepath.Join(tmpDir, "src")
	if err := os.MkdirAll(filepath.Join(source, "nested", "deep"), 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}

	files := []struct {
		relPath  string
		contents string
	}{
		{"root.txt", "root"},
		{filepath.Join("nested", "child.txt"), "child"},
		{filepath.Join("nested", "deep", "leaf.txt"), "leaf"},
	}

	for _, f := range files {
		target := filepath.Join(source, f.relPath)
		if err := os.WriteFile(target, []byte(f.contents), 0o644); err != nil {
			t.Fatalf("write %s failed: %v", f.relPath, err)
		}
	}

	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	added, err := b.AddDirectory(source, "assets", false)
	if err != nil {
		t.Fatalf("AddDirectory failed: %v", err)
	}

	expectedDirs := []string{
		"assets",
		"assets/nested",
		"assets/nested/deep",
	}
	for _, d := range expectedDirs {
		if _, ok := b.directories[d]; !ok {
			t.Fatalf("expected directory %s to be created", d)
		}
	}

	expectedFiles := []string{
		"assets/root.txt",
		"assets/nested/child.txt",
		"assets/nested/deep/leaf.txt",
	}
	for _, f := range expectedFiles {
		if !containsString(b.GetFileList(), f) {
			t.Fatalf("expected file list to contain %s", f)
		}
	}

	if !containsString(added, "assets/nested/") {
		t.Fatalf("expected AddDirectory to report assets/nested/ (got %v)", added)
	}
}

func TestAddFileEmptyDoesNotAllocateDataBlocks(t *testing.T) {
	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	if err := b.AddFile("", "empty", []byte{}); err != nil {
		t.Fatalf("AddFile failed: %v", err)
	}

	hash := HashName("empty")
	headerBlock := b.rootBlock.HashTable[hash]
	if headerBlock == 0 {
		t.Fatalf("root hash entry for empty should not be zero")
	}

	if headerBlock >= adf.TotalBlocks {
		t.Fatalf("header block %d out of range", headerBlock)
	}
	offset := int(headerBlock) * adf.BlockSize
	block := b.disk.Data[offset : offset+adf.BlockSize]

	if got := adf.GetLong(block, adf.OffsetHighSeq); got != 0 {
		t.Fatalf("high seq = %d, want 0 for empty file", got)
	}
	if got := adf.GetLong(block, adf.OffsetFirstDataLong); got != 0 {
		t.Fatalf("first data pointer = %d, want 0", got)
	}
	if got := adf.GetLong(block, adf.OffsetFirstDataPtr); got != 0 {
		t.Fatalf("data block pointer slot should be zero, got %d", got)
	}
}

func TestCaseInsensitiveDirectoryReuseAndCollisions(t *testing.T) {
	t.Run("reuses lowercase s directory for startup-sequence", func(t *testing.T) {
		b := NewBuilder("TestDisk")
		if err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}

		if err := b.AddFile("s", "user-startup", []byte("echo hi\n")); err != nil {
			t.Fatalf("AddFile to s failed: %v", err)
		}
		if err := b.CreateStartupSequence("demo.exe"); err != nil {
			t.Fatalf("CreateStartupSequence failed: %v", err)
		}
		if err := b.Finalize(); err != nil {
			t.Fatalf("Finalize failed: %v", err)
		}

		if len(b.directories) != 1 {
			t.Fatalf("expected 1 directory (reused s), got %d: %v", len(b.directories), b.GetDirectories())
		}
		sDir := b.directories["s"]
		if sDir == nil {
			t.Fatal("expected directory 's' to exist")
		}
		if !containsString(b.GetFileList(), "s/startup-sequence") {
			t.Fatalf("expected s/startup-sequence in file list, got %v", b.GetFileList())
		}

		// Root hash slot for "S" must have a single directory entry (no chained duplicate)
		sDirBlock := readDiskBlock(t, b.disk, sDir.BlockNum)
		if next := adf.GetLong(sDirBlock, adf.OffsetNextHash); next != 0 {
			t.Fatalf("expected single S directory in root hash chain, got next_hash = %d", next)
		}
	})

	t.Run("rejects case-insensitive duplicate files without leaking blocks", func(t *testing.T) {
		b := NewBuilder("TestDisk")
		if err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}

		if err := b.AddFile("Data", "readme.txt", []byte("one")); err != nil {
			t.Fatalf("first AddFile failed: %v", err)
		}
		freeBefore := b.GetFreeBlocks()

		if err := b.AddFile("data", "README.TXT", []byte("two")); err == nil {
			t.Fatal("expected case-insensitive duplicate file to fail")
		}
		if got := b.GetFreeBlocks(); got != freeBefore {
			t.Fatalf("free blocks changed on failed duplicate AddFile: got %d, want %d", got, freeBefore)
		}
	})

	t.Run("rejects file and directory name collisions", func(t *testing.T) {
		b := NewBuilder("TestDisk")
		if err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}

		// Executable named "s" collides with S/startup-sequence directory
		if err := b.AddFile("", "s", []byte("exe")); err != nil {
			t.Fatalf("AddFile('s') failed: %v", err)
		}
		freeBefore := b.GetFreeBlocks()
		if err := b.CreateStartupSequence("s"); err == nil {
			t.Fatal("expected CreateStartupSequence to fail when root file 's' already exists")
		}
		if got := b.GetFreeBlocks(); got != freeBefore {
			t.Fatalf("free blocks changed on failed CreateStartupSequence: got %d, want %d", got, freeBefore)
		}

		// Adding a file with the same name as an existing directory must also fail
		if _, err := b.getOrCreateDir("Assets"); err != nil {
			t.Fatalf("getOrCreateDir('Assets') failed: %v", err)
		}
		freeBefore = b.GetFreeBlocks()
		if err := b.AddFile("", "assets", []byte("conflict")); err == nil {
			t.Fatal("expected AddFile('assets') to fail when directory 'Assets' exists")
		}
		if got := b.GetFreeBlocks(); got != freeBefore {
			t.Fatalf("free blocks changed on failed file-vs-dir AddFile: got %d, want %d", got, freeBefore)
		}
	})
}

func TestCreateStartupSequenceQuoting(t *testing.T) {
	tests := []struct {
		name     string
		execName string
		want     string
	}{
		{"plain executable", "demo.exe", "demo.exe\n"},
		{"with spaces", "My Demo.exe", "\"My Demo.exe\"\n"},
		{"with semicolon and redirection", "run;me>out", "\"run;me>out\"\n"},
		{"with quotes and asterisk", "a\"b*c", "\"a*\"b**c\"\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewBuilder("TestDisk")
			if err := b.Build(); err != nil {
				t.Fatalf("Build failed: %v", err)
			}
			if err := b.CreateStartupSequence(tt.execName); err != nil {
				t.Fatalf("CreateStartupSequence(%q) failed: %v", tt.execName, err)
			}
			if err := b.Finalize(); err != nil {
				t.Fatalf("Finalize failed: %v", err)
			}

			sDir := b.directories["S"]
			if sDir == nil {
				t.Fatal("expected S directory")
			}
			sDirBlock := readDiskBlock(t, b.disk, sDir.BlockNum)
			fhBlockNum := adf.GetLong(sDirBlock, adf.OffsetHashTable+HashName("startup-sequence"))
			if fhBlockNum == 0 {
				t.Fatal("startup-sequence header block not found")
			}
			fhBlock := readDiskBlock(t, b.disk, fhBlockNum)
			firstData := adf.GetLong(fhBlock, adf.OffsetFirstDataLong)
			dataBlock := readDiskBlock(t, b.disk, firstData)
			dataSize := adf.GetLong(dataBlock, adf.OffsetHashTableSize)
			got := string(dataBlock[24 : 24+dataSize])
			if got != tt.want {
				t.Fatalf("startup-sequence content = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateFilenameAndLatin1Storage(t *testing.T) {
	// Valid 30-character Latin-1 name (UTF-8 byte length > 30, Amiga Latin-1 length == 30)
	thirtyAccented := "éééééééééééééééééééééééééééééé"
	if err := ValidateFilename(thirtyAccented); err != nil {
		t.Fatalf("expected 30 Latin-1 chars to be valid, got: %v", err)
	}

	invalidNames := []string{
		"",
		".",
		"..",
		"a/b",
		"a:b",
		"a\\b",
		"bad\x00name",
		"bad\x1fname",
		"bad\x7fname",
		"bad\u0085name",
		"emoji😀",
		thirtyAccented + "a",
	}
	for _, name := range invalidNames {
		if err := ValidateFilename(name); err == nil {
			t.Errorf("ValidateFilename(%q) succeeded, expected error", name)
		}
	}
}

func TestGetFileListAndGetDirectoriesSortedAndCloned(t *testing.T) {
	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	for _, item := range []struct{ dir, name string }{
		{"zdir", "b.txt"},
		{"adir/sub", "c.txt"},
		{"", "zroot.txt"},
		{"", "aroot.txt"},
	} {
		if err := b.AddFile(item.dir, item.name, []byte("x")); err != nil {
			t.Fatalf("AddFile(%q, %q) failed: %v", item.dir, item.name, err)
		}
	}

	files := b.GetFileList()
	wantFiles := []string{"adir/sub/c.txt", "aroot.txt", "zdir/b.txt", "zroot.txt"}
	if !slices.Equal(files, wantFiles) {
		t.Fatalf("GetFileList() = %v, want %v", files, wantFiles)
	}
	files[0] = "mutated"
	if b.GetFileList()[0] == "mutated" {
		t.Fatal("mutating GetFileList() slice mutated Builder internal state")
	}

	dirs := b.GetDirectories()
	wantDirs := []string{"adir", "adir/sub", "zdir"}
	if !slices.Equal(dirs, wantDirs) {
		t.Fatalf("GetDirectories() = %v, want %v", dirs, wantDirs)
	}
}

func TestAddDirectoryEmptyAndSymlinks(t *testing.T) {
	t.Run("preserves empty directory when not flattened", func(t *testing.T) {
		emptyDir := filepath.Join(t.TempDir(), "saves")
		if err := os.MkdirAll(emptyDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		b := NewBuilder("TestDisk")
		if err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if _, err := b.AddDirectory(emptyDir, "saves", false); err != nil {
			t.Fatalf("AddDirectory failed: %v", err)
		}
		if err := b.Finalize(); err != nil {
			t.Fatalf("Finalize failed: %v", err)
		}

		savesDir := b.directories["saves"]
		if savesDir == nil {
			t.Fatal("expected empty directory 'saves' to be created")
		}
		if !hashChainContainsBlock(t, b.disk, adf.RootBlock, HashName("saves"), savesDir.BlockNum) {
			t.Fatal("expected 'saves' directory in root hash table on disk")
		}
	})

	t.Run("follows symlinked directories and detects loops", func(t *testing.T) {
		tmp := t.TempDir()
		realTarget := filepath.Join(tmp, "real")
		if err := os.MkdirAll(realTarget, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(realTarget, "item.txt"), []byte("ok"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}

		linkDir := filepath.Join(tmp, "linked")
		if err := os.Symlink(realTarget, linkDir); err != nil {
			t.Skipf("symlinks unavailable in test environment: %v", err)
		}

		for _, flatten := range []bool{false, true} {
			b := NewBuilder("TestDisk")
			if err := b.Build(); err != nil {
				t.Fatalf("Build failed: %v", err)
			}
			dest := "linked"
			if flatten {
				dest = ""
			}
			if _, err := b.AddDirectory(linkDir, dest, flatten); err != nil {
				t.Fatalf("AddDirectory(flatten=%v) on symlinked dir failed: %v", flatten, err)
			}
		}

		// Create a symlink cycle inside realTarget and verify cycle detection
		if err := os.Symlink(realTarget, filepath.Join(realTarget, "loop")); err != nil {
			t.Skipf("nested symlink unavailable: %v", err)
		}
		b := NewBuilder("TestDisk")
		if err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if _, err := b.AddDirectory(realTarget, "real", false); err == nil {
			t.Fatal("expected symlink loop error, got nil")
		}
	})
}

func TestHashChainsSortedByAscendingBlockNumber(t *testing.T) {
	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Find 4 distinct names that hash to the exact same OFS bucket
	targetHash := HashName("S")
	var colliding []string
	for i := range 10000 {
		candidate := filepath.Base(string(rune('a'+(i%26))) + string(rune('a'+((i/26)%26))) + string(rune('0'+((i/676)%10))))
		if HashName(candidate) == targetHash {
			colliding = append(colliding, candidate)
			if len(colliding) == 4 {
				break
			}
		}
	}
	if len(colliding) < 4 {
		t.Fatalf("failed to generate colliding names, got %v", colliding)
	}

	// First entry is a directory; later entries are files; then mutate the first directory
	// afterwards to ensure its cached HashChain stays intact when rewritten.
	if _, err := b.getOrCreateDir(colliding[0]); err != nil {
		t.Fatalf("getOrCreateDir failed: %v", err)
	}
	if err := b.AddFile("", colliding[1], []byte("one")); err != nil {
		t.Fatalf("AddFile 1 failed: %v", err)
	}
	if err := b.AddFile("", colliding[2], []byte("two")); err != nil {
		t.Fatalf("AddFile 2 failed: %v", err)
	}
	// Rewrite colliding[0] directory after it already has a next_hash successor
	if err := b.AddFile(colliding[0], "inside.txt", []byte("inside")); err != nil {
		t.Fatalf("AddFile inside dir failed: %v", err)
	}

	// Exhaust upper blocks (>= 880) so the 4th colliding entry wraps around to a lower block (< 880)
	for blockNum := adf.RootBlock; blockNum < adf.TotalBlocks; blockNum++ {
		b.bitmap.Allocate(blockNum)
	}
	if err := b.AddFile("", colliding[3], []byte("wrapped")); err != nil {
		t.Fatalf("AddFile 3 (wrapped) failed: %v", err)
	}
	if err := b.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	root := readDiskBlock(t, b.disk, adf.RootBlock)
	curr := adf.GetLong(root, adf.OffsetHashTable+targetHash)
	var chain []uint32
	for curr != 0 {
		chain = append(chain, curr)
		blk := readDiskBlock(t, b.disk, curr)
		if got, want := adf.GetLong(blk, adf.OffsetChecksum), adf.CalculateChecksum(blk, adf.OffsetChecksum); got != want {
			t.Fatalf("invalid checksum on chained block %d: got 0x%X, want 0x%X", curr, got, want)
		}
		curr = adf.GetLong(blk, adf.OffsetNextHash)
		if len(chain) > 10 {
			t.Fatalf("loop in hash chain: %v", chain)
		}
	}

	if len(chain) != 4 {
		t.Fatalf("hash chain length = %d (%v), want 4", len(chain), chain)
	}
	if chain[0] >= adf.RootBlock {
		t.Fatalf("expected wrapped block (< %d) at head of chain, got %v", adf.RootBlock, chain)
	}
	for i := 1; i < len(chain); i++ {
		if chain[i] <= chain[i-1] {
			t.Fatalf("hash chain not strictly ascending: %v", chain)
		}
	}
}

func TestBuilderPreconditionsAndDiskFullAtomicity(t *testing.T) {
	uninit := NewBuilder("Valid")
	if err := uninit.AddFile("", "a.txt", []byte("x")); err == nil {
		t.Fatal("expected AddFile before Build() to return error")
	}
	if err := uninit.Finalize(); err == nil {
		t.Fatal("expected Finalize before Build() to return error")
	}

	badLabel := NewBuilder("bad:label")
	if err := badLabel.Build(); err == nil {
		t.Fatal("expected Build() to reject invalid volume label")
	}

	// Disk-full check must happen before creating intermediate directories
	b := NewBuilder("TestDisk")
	if err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	// Leave only 2 free blocks, then attempt to add "a/b/file.bin" requiring 2 dirs + 1 header + 1 data = 4 blocks
	for b.GetFreeBlocks() > 2 {
		b.bitmap.AllocateNext()
	}
	if err := b.AddFile("a/b", "file.bin", []byte("hello")); err == nil {
		t.Fatal("expected disk full error")
	}
	if len(b.directories) != 0 {
		t.Fatalf("expected no partial directories on disk-full failure, got %v", b.GetDirectories())
	}
	if got := b.GetFreeBlocks(); got != 2 {
		t.Fatalf("expected free blocks to remain 2, got %d", got)
	}
}

func containsString(items []string, target string) bool {
	return slices.Contains(items, target)
}

func readDiskBlock(t *testing.T, disk *adf.Disk, blockNum uint32) []byte {
	t.Helper()
	if blockNum >= adf.TotalBlocks {
		t.Fatalf("block %d out of range", blockNum)
	}
	offset := int(blockNum) * adf.BlockSize
	return disk.Data[offset : offset+adf.BlockSize]
}

func hashChainContainsBlock(t *testing.T, disk *adf.Disk, dirBlockNum uint32, hashIdx int, targetBlock uint32) bool {
	t.Helper()
	dirBlock := readDiskBlock(t, disk, dirBlockNum)
	curr := adf.GetLong(dirBlock, adf.OffsetHashTable+hashIdx)
	for steps := 0; curr != 0 && steps < adf.TotalBlocks; steps++ {
		if curr == targetBlock {
			return true
		}
		entryBlock := readDiskBlock(t, disk, curr)
		curr = adf.GetLong(entryBlock, adf.OffsetNextHash)
	}
	return false
}
