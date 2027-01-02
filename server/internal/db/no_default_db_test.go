package db

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Story 111: no test may carry a default database address, so a plain `go test` can never reach
// the shared dev database. The database tests read TEST_DATABASE_URL only.
func TestNoDefaultDatabaseAddressInTests(t *testing.T) {
	// Built from parts so this file does not match itself.
	banned := []string{
		"127.0.0." + "1:5432",
		"local" + "host:5432",
		"[::" + "1]:5432",
		"macker:macker" + "@",
	}
	root := filepath.Join("..", "..") // server/
	self := "no_default_db_test.go"
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, "_test.go") || d.Name() == self {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, s := range banned {
				if strings.Contains(line, s) {
					t.Errorf("%s:%d has a default database address (%q); use TEST_DATABASE_URL only", p, i+1, s)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
