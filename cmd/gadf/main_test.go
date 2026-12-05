package main

import (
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
