// gadf - Create bootable Amiga ADF disk images from executables
//
// This tool creates ADF (Amiga Disk File) images that boot and run
// a specified executable, compatible with AmigaDOS 1.2+ (OFS filesystem).
package main

import (
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/sphair/gadf/pkg/adf"
	"github.com/sphair/gadf/pkg/ofs"
)

var version = "dev"

func resolveVersion(ldflagsVersion, buildInfoVersion string) string {
	v := ldflagsVersion
	if v == "dev" && buildInfoVersion != "" && buildInfoVersion != "(devel)" {
		v = buildInfoVersion
	}
	return strings.TrimPrefix(v, "v")
}

func versionString() string {
	if version != "dev" {
		return resolveVersion(version, "")
	}

	buildInfoVersion := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		buildInfoVersion = info.Main.Version
	}
	return resolveVersion(version, buildInfoVersion)
}

func main() {
	inputFile := flag.String("i", "", "Input executable file (required)")
	outputFile := flag.String("a", "", "Output ADF filename (default: <input>.adf)")
	label := flag.String("l", "", "Volume label (default: input filename, max 30 chars)")
	flatten := flag.Bool("f", false, "Flatten directory structure (recurse but put all files at root)")
	shellSuppress := flag.Bool("s", false, "Suppress shell window on boot (KS 2.0+ only, uses expansion.library)")
	showVersion := flag.Bool("version", false, "Show version information")
	showHelp := flag.Bool("h", false, "Show help")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "gadf v%s - Create bootable Amiga ADF disk images\n\n", versionString())
		fmt.Fprintf(os.Stderr, "Usage: gadf -i <executable> [options] [files/directories...]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		fmt.Fprintf(os.Stderr, "  -i <file>      Input executable file (required)\n")
		fmt.Fprintf(os.Stderr, "  -a <file>      Output ADF filename (default: <input>.adf)\n")
		fmt.Fprintf(os.Stderr, "  -l <label>     Volume label (default: input filename, max 30 chars)\n")
		fmt.Fprintf(os.Stderr, "  -f             Flatten directory structure (put all files at root)\n")
		fmt.Fprintf(os.Stderr, "  -s             Suppress shell window on boot\n")
		fmt.Fprintf(os.Stderr, "  -h             Show this help\n")
		fmt.Fprintf(os.Stderr, "  -version       Show version information\n")
		fmt.Fprintf(os.Stderr, "\nAdditional files/directories can be specified as arguments after the flags.\n")
		fmt.Fprintf(os.Stderr, "Directories are always processed recursively.\n")
		fmt.Fprintf(os.Stderr, "\nBootblock modes:\n")
		fmt.Fprintf(os.Stderr, "  Default        Simple boot code, works on all Kickstart versions (1.2+)\n")
		fmt.Fprintf(os.Stderr, "  -s             Uses expansion.library to suppress shell window (KS 2.0+)\n")
		fmt.Fprintf(os.Stderr, "                 This option works with KS 1.2+, it just won't suppress the shell window\n")
		fmt.Fprintf(os.Stderr, "\nThe generated ADF will boot and run the executable on AmigaDOS 1.2+\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe                          # Creates demo.adf\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe -a mydisk.adf            # Custom output name\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe -l \"My Demo\"             # Custom volume label\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe data/ music/             # Include directories\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe -f data/                 # Include directory (flatten to root)\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe readme.txt data/ img/    # Mix files and directories\n")
		fmt.Fprintf(os.Stderr, "  gadf -i demo.exe -s                       # Suppress shell on KS 2.0+\n")
	}

	flag.Parse()

	if *showVersion {
		fmt.Printf("gadf v%s\n", versionString())
		fmt.Println("Create bootable Amiga ADF disk images from executables")
		fmt.Println("Compatible with AmigaDOS 1.2+ (OFS filesystem)")
		os.Exit(0)
	}

	if *showHelp {
		flag.Usage()
		os.Exit(0)
	}

	if *inputFile == "" {
		fmt.Fprintln(os.Stderr, "Error: input file (-i) is required")
		fmt.Fprintln(os.Stderr, "")
		flag.Usage()
		os.Exit(1)
	}

	inputInfo, err := os.Stat(*inputFile)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "Error: input file does not exist: %s\n", *inputFile)
		} else {
			fmt.Fprintf(os.Stderr, "Error: cannot access input file '%s': %v\n", *inputFile, err)
		}
		os.Exit(1)
	}
	if inputInfo.IsDir() {
		fmt.Fprintf(os.Stderr, "Error: input file '%s' is a directory\n", *inputFile)
		os.Exit(1)
	}
	if !inputInfo.Mode().IsRegular() {
		fmt.Fprintf(os.Stderr, "Error: input file '%s' is not a regular file\n", *inputFile)
		os.Exit(1)
	}

	output := *outputFile
	if output == "" {
		output = defaultStem(*inputFile) + ".adf"
	}

	if sameHostPath(output, *inputFile) {
		fmt.Fprintf(os.Stderr, "Error: output ADF '%s' would overwrite input file '%s'\n", output, *inputFile)
		os.Exit(1)
	}

	volumeLabel := *label
	if volumeLabel == "" {
		volumeLabel = defaultStem(*inputFile)
	}

	if runes := []rune(volumeLabel); len(runes) > adf.MaxFilenameLen {
		volumeLabel = string(runes[:adf.MaxFilenameLen])
		fmt.Printf("Warning: volume label truncated to %d characters: %s\n", adf.MaxFilenameLen, volumeLabel)
	}

	if err := ofs.ValidateFilename(volumeLabel); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid volume label: %v\n", err)
		os.Exit(1)
	}

	execName := filepath.Base(*inputFile)
	if err := ofs.ValidateFilename(execName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid executable filename: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Creating ADF: %s\n", output)
	fmt.Printf("  Volume label: %s\n", volumeLabel)
	fmt.Printf("  Executable: %s\n", execName)
	if *shellSuppress {
		fmt.Println("  Bootblock: with shell-suppress")
	} else {
		fmt.Println("  Bootblock: standard")
	}

	builder := ofs.NewBuilder(volumeLabel)
	builder.SetMinimalBoot(!*shellSuppress)

	if err := builder.Build(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to initialize disk: %v\n", err)
		os.Exit(1)
	}

	if err := builder.AddFileFromDisk("", *inputFile); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to add executable: %v\n", err)
		os.Exit(1)
	}

	additionalItems := flag.Args()
	for _, item := range additionalItems {
		info, err := os.Stat(item)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: cannot access '%s': %v\n", item, err)
			os.Exit(1)
		}

		if info.IsDir() {
			if isPathInsideDir(output, item) {
				fmt.Fprintf(os.Stderr, "Error: output ADF '%s' cannot be inside included directory '%s'\n", output, item)
				os.Exit(1)
			}

			destDir := ""
			if !*flatten {
				destDir, err = resolveDestDirName(item)
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
					os.Exit(1)
				}
			}

			if _, err := builder.AddDirectory(item, destDir, *flatten); err != nil {
				fmt.Fprintf(os.Stderr, "Error: failed to add directory '%s': %v\n", item, err)
				os.Exit(1)
			}
		} else {
			if sameHostPath(output, item) {
				fmt.Fprintf(os.Stderr, "Error: output ADF '%s' would overwrite included file '%s'\n", output, item)
				os.Exit(1)
			}

			if err := builder.AddFileFromDisk("", item); err != nil {
				fmt.Fprintf(os.Stderr, "Error: failed to add file '%s': %v\n", item, err)
				os.Exit(1)
			}
		}
	}

	if err := builder.CreateStartupSequence(execName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create startup-sequence: %v\n", err)
		os.Exit(1)
	}

	if err := builder.Finalize(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to finalize disk: %v\n", err)
		os.Exit(1)
	}

	if err := builder.Save(output); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to save ADF: %v\n", err)
		os.Exit(1)
	}

	totalBlocks := adf.TotalBlocks
	freeBlocks := builder.GetFreeBlocks()
	usedBlocks := totalBlocks - freeBlocks
	usedPercent := (usedBlocks * 100) / totalBlocks

	fmt.Printf("\nSuccess! %d blocks used (%d%% of total %d, %d free)\n\n", usedBlocks, usedPercent, totalBlocks, freeBlocks)

	fmt.Println("ADF structure:")
	fmt.Print(formatADFStructure(builder.GetDirectories(), builder.GetFileList()))
}

func defaultStem(inputPath string) string {
	base := filepath.Base(inputPath)
	ext := filepath.Ext(base)
	if ext != "" && ext != base {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

func resolveDestDirName(dirPath string) (string, error) {
	cleaned := filepath.Clean(dirPath)
	base := filepath.Base(cleaned)
	if base == "." || base == ".." || base == string(filepath.Separator) || base == "/" || base == "\\" {
		abs, err := filepath.Abs(cleaned)
		if err != nil {
			return "", fmt.Errorf("cannot resolve directory '%s': %w", dirPath, err)
		}
		base = filepath.Base(abs)
	}
	if base == "." || base == ".." || base == string(filepath.Separator) || base == "/" || base == "\\" || strings.HasSuffix(base, ":") {
		return "", fmt.Errorf("cannot derive Amiga directory name from root path '%s' (use -f to flatten)", dirPath)
	}
	return base, nil
}

func canonicalHostPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	// Output file may not exist yet; resolve symlinks on its parent directory
	parent := filepath.Dir(abs)
	if realParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(realParent, filepath.Base(abs)), nil
	}
	return abs, nil
}

func sameHostPath(a, b string) bool {
	if infoA, errA := os.Stat(a); errA == nil {
		if infoB, errB := os.Stat(b); errB == nil && os.SameFile(infoA, infoB) {
			return true
		}
	}
	ca, errA := canonicalHostPath(a)
	cb, errB := canonicalHostPath(b)
	if errA != nil || errB != nil {
		return false
	}
	if filepath.Separator == '\\' {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func isPathInsideDir(filePath, dirPath string) bool {
	cf, errF := canonicalHostPath(filePath)
	cd, errD := canonicalHostPath(dirPath)
	if errF != nil || errD != nil {
		return false
	}
	rel, err := filepath.Rel(cd, cf)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func formatADFStructure(dirs, files []string) string {
	filesByDir := make(map[string][]string)
	rootFiles := []string{}

	for _, file := range files {
		dir := path.Dir(file)
		if dir == "." {
			rootFiles = append(rootFiles, path.Base(file))
		} else {
			filesByDir[dir] = append(filesByDir[dir], path.Base(file))
		}
	}

	sortedDirs := slices.Clone(dirs)
	slices.Sort(sortedDirs)
	slices.Sort(rootFiles)

	var sb strings.Builder
	for _, file := range rootFiles {
		fmt.Fprintf(&sb, "  %s\n", file)
	}

	for _, dir := range sortedDirs {
		fmt.Fprintf(&sb, "  %s/\n", dir)
		dirFiles := slices.Clone(filesByDir[dir])
		slices.Sort(dirFiles)
		for _, file := range dirFiles {
			fmt.Fprintf(&sb, "    %s\n", file)
		}
	}
	return sb.String()
}
