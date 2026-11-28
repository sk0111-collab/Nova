package migrations

import (
	"regexp"
	"strings"
	"testing"
)

var createTableRE = regexp.MustCompile(`(?m)^CREATE TABLE\s+([a-z_]+)`)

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

	if ups != 7 || downs != 7 {
		t.Fatalf("found %d up and %d down migrations, want 7 each", ups, downs)
	}
}

func TestDownMigrationsDropEveryUpTable(t *testing.T) {
	entries, err := FS.ReadDir(".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		up, err := FS.ReadFile(entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		downName := strings.TrimSuffix(entry.Name(), ".up.sql") + ".down.sql"
		down, err := FS.ReadFile(downName)
		if err != nil {
			t.Fatalf("read %s: %v", downName, err)
		}
		for _, match := range createTableRE.FindAllStringSubmatch(string(up), -1) {
			table := match[1]
			want := "DROP TABLE IF EXISTS " + table + ";"
			if !strings.Contains(string(down), want) {
				t.Errorf("%s does not drop %s created by %s", downName, table, entry.Name())
			}
		}
	}
}
