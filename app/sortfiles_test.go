package main

import (
	"os"
	"testing"
)

func TestSortFilesIn(t *testing.T) {
	t.Setenv("SQLITE_TMPDIR", "")
	if err := sortFilesIn("/data"); err != nil || os.Getenv("SQLITE_TMPDIR") != "/data" {
		t.Fatalf("SQLITE_TMPDIR=%q, %v", os.Getenv("SQLITE_TMPDIR"), err)
	}
	if err := sortFilesIn("/other"); err != nil || os.Getenv("SQLITE_TMPDIR") != "/data" {
		t.Fatalf("a folder already chosen was replaced by %q, %v", os.Getenv("SQLITE_TMPDIR"), err)
	}
}
