package migrations

import (
	"strings"
	"testing"
)

func TestUpAndDownFilesArePaired(t *testing.T) {
	entries, err := FS.ReadDir(".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}

	var ups, downs int
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		contents, err := FS.ReadFile(entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if len(strings.TrimSpace(string(contents))) == 0 {
			t.Fatalf("%s is empty", entry.Name())
		}

		switch {
		case strings.HasSuffix(entry.Name(), ".up.sql"):
			ups++
			down := strings.TrimSuffix(entry.Name(), ".up.sql") + ".down.sql"
			if _, err := FS.ReadFile(down); err != nil {
				t.Fatalf("%s has no matching %s: %v", entry.Name(), down, err)
			}
		case strings.HasSuffix(entry.Name(), ".down.sql"):
			downs++
			if !strings.Contains(strings.ToUpper(string(contents)), "DROP") {
				t.Fatalf("%s does not reverse its migration", entry.Name())
			}
		default:
			t.Fatalf("unexpected migration filename %q", entry.Name())
		}
	}

	if ups != 5 || downs != 5 {
		t.Fatalf("found %d up and %d down migrations, want 5 each", ups, downs)
	}
}
