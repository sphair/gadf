package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFormatADFStructureNestedDirectories(t *testing.T) {
	dirs := []string{"data/sub", "S", "data"}
	files := []string{"Test", "readme.txt", "data/top.txt", "data/sub/nested.txt", "S/startup-sequence"}

	got := formatADFStructure(dirs, files)
	want := "" +
		"  Test\n" +
		"  readme.txt\n" +
		"  S/\n" +
		"    startup-sequence\n" +
		"  data/\n" +
		"    top.txt\n" +
		"  data/sub/\n" +
		"    nested.txt\n"

	if got != want {
		t.Fatalf("formatADFStructure() =\n%s\nwant:\n%s", got, want)
	}
}

func TestDefaultStem(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"demo.exe", "demo"},
		{"path/to/Test", "Test"},
		{".demo", ".demo"},
		{".demo.exe", ".demo"},
	}
	for _, tt := range tests {
		if got := defaultStem(tt.input); got != tt.want {
			t.Errorf("defaultStem(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestResolveDestDirName(t *testing.T) {
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "assets")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer os.Chdir(origWD)
	if err := os.Chdir(sub); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	if got, err := resolveDestDirName("."); err != nil || got != "assets" {
		t.Fatalf("resolveDestDirName(\".\") = %q, %v; want \"assets\", nil", got, err)
	}
	if got, err := resolveDestDirName("data/"); err != nil || got != "data" {
		t.Fatalf("resolveDestDirName(\"data/\") = %q, %v; want \"data\", nil", got, err)
	}

	root := "/"
	if runtime.GOOS == "windows" {
		root = filepath.VolumeName(sub) + `\`
	}
	if _, err := resolveDestDirName(root); err == nil {
		t.Fatalf("resolveDestDirName(%q) succeeded, expected error for filesystem root", root)
	}
}

func TestPathCollisionHelpers(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	exe := filepath.Join(tmp, "demo.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if !sameHostPath(exe, filepath.Join(tmp, ".", "demo.exe")) {
		t.Error("expected sameHostPath to match equivalent paths")
	}
	if !isPathInsideDir(filepath.Join(dataDir, "out.adf"), dataDir) {
		t.Error("expected out.adf inside dataDir to be detected")
	}
	if isPathInsideDir(filepath.Join(tmp, "out.adf"), dataDir) {
		t.Error("did not expect sibling out.adf to be inside dataDir")
	}
}
