package main

import "os"

// sortFilesIn makes SQLite put the files of large sorts (the indexes of a
// timetable import, a history conversion) in dir unless SQLITE_TMPDIR already
// names a folder. The default is /tmp, which in the container is memory:
// importing TMB's timetable put 47 MB there. Call it before the first
// database is opened.
func sortFilesIn(dir string) error {
	if os.Getenv("SQLITE_TMPDIR") != "" {
		return nil
	}
	return os.Setenv("SQLITE_TMPDIR", dir)
}
