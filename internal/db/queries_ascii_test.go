package db

import (
	"os"
	"path/filepath"
	"testing"
)

// sqlc v1.31 (SQLite engine) counts query offsets in characters where it
// should count bytes: a multibyte character such as "§" in a comment above
// "-- name:" silently cuts the end off the generated SQL, and `sqlc diff`
// cannot notice it. Keep the query files ASCII (issue #42).
func TestQueryFilesAreASCII(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("queries", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no query files found")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		line := 1
		for i, c := range b {
			if c == '\n' {
				line++
			}
			if c > 0x7f {
				t.Errorf("%s:%d: non-ASCII byte at offset %d; sqlc would cut the query (issue #42)", f, line, i)
				break
			}
		}
	}
}
