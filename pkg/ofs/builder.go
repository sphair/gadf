// Package ofs provides OFS (Old File System) structures for AmigaDOS 1.2+
package ofs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sphair/gadf/pkg/adf"
)

// entryInfo tracks an allocated filesystem entry for case-insensitive lookup and collision detection.
type entryInfo struct {
	actualPath string
	isDir      bool
}

// Builder creates bootable ADF disk images
type Builder struct {
	disk        *adf.Disk
	bitmap      *Bitmap
	rootBlock   *RootBlock
	label       string
	minimalBoot bool // Use minimal bootblock (no expansion.library)

	// Track directories we've created (normalized paths using '/' separators)
	directories map[string]*DirBlock // actual path -> DirBlock

	// Case-insensitive index of all files and directories (canonical path -> entryInfo)
	entries map[string]entryInfo

	// Track all files added (full path on disk)
	files []string
}

// NewBuilder creates a new ADF builder (defaults to minimal bootblock)
func NewBuilder(label string) *Builder {
	return &Builder{
		disk:        adf.NewDisk(),
		bitmap:      NewBitmap(),
		label:       label,
		minimalBoot: true,
		directories: make(map[string]*DirBlock),
		entries:     make(map[string]entryInfo),
		files:       []string{},
	}
}

func (b *Builder) SetMinimalBoot(minimal bool) {
	b.minimalBoot = minimal
}

// ValidateFilename checks that name is a valid AmigaDOS OFS filename or volume label.
func ValidateFilename(name string) error {
	if len(name) == 0 {
		return fmt.Errorf("filename cannot be empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("filename cannot be %q", name)
	}
	b, ok := adf.EncodeLatin1(name)
	if !ok {
		return fmt.Errorf("filename contains characters outside Amiga Latin-1: %s", name)
	}
	if len(b) > adf.MaxFilenameLen {
		return fmt.Errorf("filename too long: %d chars (max %d)", len(b), adf.MaxFilenameLen)
	}
	for _, c := range b {
		if c == ':' || c == '/' || c == '\\' {
			return fmt.Errorf("filename contains invalid path character (%c): %s", c, name)
		}
		if c < 0x20 || (c >= 0x7F && c <= 0x9F) {
			return fmt.Errorf("filename contains control character (0x%02X): %s", c, name)
		}
	}
	return nil
}

// normalizePath converts any host-specific separators into Amiga-style paths
// and removes duplicate/leading/trailing separators.
func normalizePath(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	parts := strings.Split(path, "/")
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			filtered = append(filtered, part)
		}
	}
	return strings.Join(filtered, "/")
}

// canonicalPath returns the OFS case-folded Amiga path key used for collision checks.
func canonicalPath(path string) string {
	b := amigaBytes(normalizePath(path))
	for i, c := range b {
		b[i] = ofsUpperByte(c)
	}
	return string(b)
}

// joinAmigaPath joins path segments using '/' regardless of host OS.
func joinAmigaPath(parent, child string) string {
	parent = normalizePath(parent)
	child = normalizePath(child)
	switch {
	case parent == "":
		return child
	case child == "":
		return parent
	default:
		return parent + "/" + child
	}
}

func (b *Builder) Build() error {
	if err := ValidateFilename(b.label); err != nil {
		return fmt.Errorf("invalid volume label: %w", err)
	}

	// Reserve system blocks
	b.bitmap.AllocateSpecific(adf.RootBlock)
	b.bitmap.AllocateSpecific(adf.BitmapBlock)

	if err := WriteBootBlock(b.disk, b.minimalBoot); err != nil {
		return fmt.Errorf("failed to write bootblock: %w", err)
	}

	b.rootBlock = NewRootBlock(b.label, adf.BitmapBlock)
	return nil
}

// allocateBlocks allocates n blocks and returns their block numbers
func (b *Builder) allocateBlocks(n int) ([]uint32, error) {
	blocks := make([]uint32, n)
	for i := range n {
		blk := b.bitmap.AllocateNext()
		if blk < 0 {
			return nil, fmt.Errorf("disk full: cannot allocate block")
		}
		blocks[i] = uint32(blk)
	}
	return blocks, nil
}

// countMissingDirs returns how many new directory blocks dirPath would need.
func (b *Builder) countMissingDirs(dirPath string) int {
	norm := normalizePath(dirPath)
	if norm == "" {
		return 0
	}
	count := 0
	canon := ""
	for _, part := range strings.Split(norm, "/") {
		canon = canonicalPath(joinAmigaPath(canon, part))
		if _, exists := b.entries[canon]; !exists {
			count++
		}
	}
	return count
}

func (b *Builder) Finalize() error {
	if b.rootBlock == nil {
		return fmt.Errorf("builder not initialized: call Build() first")
	}

	if err := b.rootBlock.WriteBlock(b.disk); err != nil {
		return fmt.Errorf("failed to write rootblock: %w", err)
	}

	if err := b.bitmap.WriteBitmapBlock(b.disk, adf.BitmapBlock); err != nil {
		return fmt.Errorf("failed to write bitmap: %w", err)
	}

	return nil
}

// Save writes the disk image to a file
func (b *Builder) Save(filename string) error {
	return b.disk.Save(filename)
}

// AddFile adds a file to the disk in the specified directory.
// dirPath is "" for root, or a path like "S" or "Data/Levels".
// Supports files up to disk capacity using extension blocks.
func (b *Builder) AddFile(dirPath, name string, data []byte) error {
	if b.rootBlock == nil {
		return fmt.Errorf("builder not initialized: call Build() first")
	}
	if err := ValidateFilename(name); err != nil {
		return err
	}

	dirPath = normalizePath(dirPath)

	// Check for collisions at destination before creating directories or allocating blocks
	targetCanonPath := canonicalPath(joinAmigaPath(dirPath, name))
	if existing, exists := b.entries[targetCanonPath]; exists {
		if existing.isDir {
			return fmt.Errorf("cannot add file %q: conflicts with existing directory %q", name, existing.actualPath)
		}
		return fmt.Errorf("duplicate file %q: conflicts with existing file %q", name, existing.actualPath)
	}

	chunks := SplitFileData(data)
	numExtBlocks := RequiredExtensionBlocks(len(chunks))
	newDirBlocks := b.countMissingDirs(dirPath)

	totalBlocksNeeded := newDirBlocks + 1 + numExtBlocks + len(chunks)
	if b.bitmap.CountFree() < totalBlocksNeeded {
		return fmt.Errorf("disk full: need %d blocks for %s, only %d free", totalBlocksNeeded, name, b.bitmap.CountFree())
	}

	var parentBlock uint32
	var parentDir *DirBlock
	actualDirPath := ""

	if dirPath == "" {
		parentBlock = adf.RootBlock
	} else {
		dir, resolvedPath, err := b.resolveOrCreateDir(dirPath)
		if err != nil {
			return err
		}
		parentBlock = dir.BlockNum
		parentDir = dir
		actualDirPath = resolvedPath
	}

	headerBlockNum := b.bitmap.AllocateNext()
	if headerBlockNum < 0 {
		return fmt.Errorf("disk full: cannot allocate file header for %s", name)
	}

	extBlockNums, err := b.allocateBlocks(numExtBlocks)
	if err != nil {
		return fmt.Errorf("failed to allocate extension blocks for %s: %w", name, err)
	}
	dataBlockNums, err := b.allocateBlocks(len(chunks))
	if err != nil {
		return fmt.Errorf("failed to allocate data blocks for %s: %w", name, err)
	}

	// Create file header
	fh := NewFileHeader(uint32(headerBlockNum), parentBlock, name, uint32(len(data)))
	if err := fh.AssignDataBlocks(dataBlockNums, extBlockNums); err != nil {
		return fmt.Errorf("failed to assign data blocks for %s: %w", name, err)
	}
	fh.HashChain = b.addHashEntry(parentDir, name, uint32(headerBlockNum))

	if err := fh.WriteBlock(b.disk); err != nil {
		return fmt.Errorf("failed to write file header for %s: %w", name, err)
	}

	// Write data blocks
	for i, chunk := range chunks {
		db := NewDataBlock(dataBlockNums[i], uint32(headerBlockNum), uint32(i+1), chunk)
		if i < len(chunks)-1 {
			db.NextData = dataBlockNums[i+1]
		}
		if err := db.WriteBlock(b.disk); err != nil {
			return fmt.Errorf("failed to write data block %d for %s: %w", i, name, err)
		}
	}

	// Parent directory must be rewritten (root block is written in Finalize)
	if parentDir != nil {
		if err := parentDir.WriteBlock(b.disk); err != nil {
			return fmt.Errorf("failed to update directory %s: %w", actualDirPath, err)
		}
	}

	fullActualPath := joinAmigaPath(actualDirPath, name)
	b.entries[targetCanonPath] = entryInfo{actualPath: fullActualPath, isDir: false}
	b.files = append(b.files, fullActualPath)

	return nil
}

func (b *Builder) AddFileFromDisk(dirPath, diskPath string) error {
	info, err := os.Stat(diskPath)
	if err != nil {
		return fmt.Errorf("failed to access file %s: %w", diskPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("cannot add directory %s as file", diskPath)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported non-regular file %s", diskPath)
	}

	data, err := os.ReadFile(diskPath)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", diskPath, err)
	}

	name := filepath.Base(diskPath)
	return b.AddFile(dirPath, name, data)
}

// getOrCreateDir gets or creates a directory at the specified path
func (b *Builder) getOrCreateDir(path string) (*DirBlock, error) {
	dir, _, err := b.resolveOrCreateDir(path)
	return dir, err
}

// resolveOrCreateDir gets or creates a directory case-insensitively and returns its DirBlock and actual path.
func (b *Builder) resolveOrCreateDir(path string) (*DirBlock, string, error) {
	if b.rootBlock == nil {
		return nil, "", fmt.Errorf("builder not initialized: call Build() first")
	}
	normPath := normalizePath(path)
	if normPath == "" {
		return nil, "", nil
	}

	canonFull := canonicalPath(normPath)
	if existing, ok := b.entries[canonFull]; ok {
		if !existing.isDir {
			return nil, "", fmt.Errorf("cannot create directory %q: conflicts with existing file %q", normPath, existing.actualPath)
		}
		return b.directories[existing.actualPath], existing.actualPath, nil
	}

	parts := strings.Split(normPath, "/")

	// Validate all path components and check file collisions before allocating blocks
	checkCanon := ""
	for _, part := range parts {
		if err := ValidateFilename(part); err != nil {
			return nil, "", fmt.Errorf("invalid directory name: %w", err)
		}
		checkCanon = canonicalPath(joinAmigaPath(checkCanon, part))
		if existing, ok := b.entries[checkCanon]; ok && !existing.isDir {
			return nil, "", fmt.Errorf("cannot create directory %q: conflicts with existing file %q", part, existing.actualPath)
		}
	}

	var parentDir *DirBlock
	parentBlock := uint32(adf.RootBlock)
	currentActualPath := ""
	currentCanonPath := ""

	for _, part := range parts {
		currentCanonPath = canonicalPath(joinAmigaPath(currentCanonPath, part))

		if existing, ok := b.entries[currentCanonPath]; ok {
			currentActualPath = existing.actualPath
			dir := b.directories[currentActualPath]
			parentDir = dir
			parentBlock = dir.BlockNum
			continue
		}

		currentActualPath = joinAmigaPath(currentActualPath, part)

		blockNum := b.bitmap.AllocateNext()
		if blockNum < 0 {
			return nil, "", fmt.Errorf("disk full: cannot allocate directory block for %s", currentActualPath)
		}

		dir := NewDirBlock(uint32(blockNum), parentBlock, part)
		dir.HashChain = b.addHashEntry(parentDir, part, uint32(blockNum))

		if err := dir.WriteBlock(b.disk); err != nil {
			return nil, "", fmt.Errorf("failed to write directory block for %s: %w", currentActualPath, err)
		}

		if parentDir != nil {
			if err := parentDir.WriteBlock(b.disk); err != nil {
				return nil, "", fmt.Errorf("failed to update parent directory for %s: %w", currentActualPath, err)
			}
		}

		b.directories[currentActualPath] = dir
		b.entries[currentCanonPath] = entryInfo{actualPath: currentActualPath, isDir: true}
		parentDir = dir
		parentBlock = dir.BlockNum
	}

	return parentDir, currentActualPath, nil
}

// formatStartupCommand formats an executable filename for S/startup-sequence
// as Amiga Latin-1 bytes, quoting and escaping AmigaDOS CLI metacharacters when needed.
func formatStartupCommand(executableName string) []byte {
	const amigaCLISpecial = " \";<>*?=+|&()[]#~'`"
	raw := amigaBytes(executableName)
	if !strings.ContainsAny(executableName, amigaCLISpecial) {
		return raw
	}
	out := make([]byte, 0, len(raw)+4)
	out = append(out, '"')
	for _, c := range raw {
		switch c {
		case '*', '"':
			out = append(out, '*', c)
		default:
			out = append(out, c)
		}
	}
	out = append(out, '"')
	return out
}

// CreateStartupSequence creates the S/startup-sequence file
func (b *Builder) CreateStartupSequence(executableName string) error {
	if err := ValidateFilename(executableName); err != nil {
		return err
	}
	if _, err := b.getOrCreateDir("S"); err != nil {
		return err
	}

	content := append(formatStartupCommand(executableName), '\n')
	return b.AddFile("S", "startup-sequence", content)
}

// AddDirectory adds all files from a directory recursively.
// If flatten is true, all files are placed at destPath (flattening the structure).
// If flatten is false, the directory structure is preserved (including empty directories).
// Symbolic links are followed with cycle detection.
// Returns a list of added items (files and directories) for reporting.
func (b *Builder) AddDirectory(sourcePath, destPath string, flatten bool) ([]string, error) {
	if b.rootBlock == nil {
		return nil, fmt.Errorf("builder not initialized: call Build() first")
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to access directory %s: %w", sourcePath, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", sourcePath)
	}

	destPath = normalizePath(destPath)
	activeRealDirs := make(map[string]bool)

	var added []string
	if !flatten && destPath != "" {
		_, existed := b.entries[canonicalPath(destPath)]
		if _, err := b.getOrCreateDir(destPath); err != nil {
			return nil, fmt.Errorf("failed to create directory %s: %w", destPath, err)
		}
		if !existed {
			added = append(added, destPath+"/")
		}
	}

	subAdded, err := b.walkDirectory(sourcePath, destPath, flatten, activeRealDirs)
	if err != nil {
		return added, err
	}
	added = append(added, subAdded...)
	return added, nil
}

func resolveRealPath(p string) (string, error) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return filepath.Abs(p)
	}
	return filepath.Abs(real)
}

func (b *Builder) walkDirectory(sourcePath, destPath string, flatten bool, activeRealDirs map[string]bool) ([]string, error) {
	realDir, err := resolveRealPath(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve directory %s: %w", sourcePath, err)
	}
	if activeRealDirs[realDir] {
		return nil, fmt.Errorf("symlink loop detected at %s", sourcePath)
	}
	activeRealDirs[realDir] = true
	defer delete(activeRealDirs, realDir)

	var added []string
	entries, err := os.ReadDir(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory %s: %w", sourcePath, err)
	}

	for _, entry := range entries {
		srcFilePath := filepath.Join(sourcePath, entry.Name())
		info, err := os.Stat(srcFilePath)
		if err != nil {
			return added, fmt.Errorf("failed to access %s: %w", srcFilePath, err)
		}

		if info.IsDir() {
			nextDest := destPath
			if !flatten {
				nextDest = joinAmigaPath(destPath, entry.Name())
				if _, err := b.getOrCreateDir(nextDest); err != nil {
					return added, fmt.Errorf("failed to create directory %s: %w", nextDest, err)
				}
				added = append(added, nextDest+"/")
			}

			subAdded, err := b.walkDirectory(srcFilePath, nextDest, flatten, activeRealDirs)
			if err != nil {
				return added, err
			}
			added = append(added, subAdded...)
			continue
		}

		if err := b.AddFileFromDisk(destPath, srcFilePath); err != nil {
			return added, err
		}

		if destPath == "" {
			added = append(added, entry.Name())
		} else {
			added = append(added, joinAmigaPath(destPath, entry.Name()))
		}
	}

	return added, nil
}

// addHashEntry inserts blockNum into the parent hash bucket in ascending block-number order
// per the AmigaDOS OFS specification, updating any predecessor block on disk and returning
// the next_hash pointer to store in the new entry.
func (b *Builder) addHashEntry(parentDir *DirBlock, name string, blockNum uint32) uint32 {
	index := HashName(name)
	var table *[HashTableSize]uint32
	if parentDir != nil {
		table = &parentDir.HashTable
	} else {
		table = &b.rootBlock.HashTable
	}

	head := table[index]
	if head == 0 || blockNum < head {
		table[index] = blockNum
		return head
	}

	curr := head
	for range adf.TotalBlocks {
		currOffset := int(curr) * adf.BlockSize
		currBlock := b.disk.Data[currOffset : currOffset+adf.BlockSize]
		next := adf.GetLong(currBlock, adf.OffsetNextHash)
		if next == 0 || blockNum < next {
			adf.PutLong(currBlock, adf.OffsetNextHash, blockNum)
			adf.SetBlockChecksum(currBlock, adf.OffsetChecksum)
			for _, dir := range b.directories {
				if dir.BlockNum == curr {
					dir.HashChain = blockNum
					break
				}
			}
			return next
		}
		curr = next
	}
	return 0
}

// GetFreeBlocks returns the number of free blocks remaining
func (b *Builder) GetFreeBlocks() int {
	return b.bitmap.CountFree()
}

// GetFileList returns a sorted list of all files on the disk
func (b *Builder) GetFileList() []string {
	files := slices.Clone(b.files)
	slices.Sort(files)
	return files
}

// GetDirectories returns a sorted list of all directories on the disk
func (b *Builder) GetDirectories() []string {
	dirs := make([]string, 0, len(b.directories))
	for dir := range b.directories {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return dirs
}
