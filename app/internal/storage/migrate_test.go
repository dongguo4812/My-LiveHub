package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveDirectoryContentsMergesWithoutOverwriting(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy")
	destination := filepath.Join(root, "current")
	if err := os.MkdirAll(filepath.Join(source, "nested"), 0o700); err != nil { t.Fatal(err) }
	if err := os.MkdirAll(filepath.Join(destination, "nested"), 0o700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(source, "conflict.txt"), []byte("legacy"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(destination, "conflict.txt"), []byte("current"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(source, "nested", "move.txt"), []byte("move"), 0o600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(destination, "nested", "keep.txt"), []byte("keep"), 0o600); err != nil { t.Fatal(err) }

	moved, conflicts, err := MoveDirectoryContents(source, destination)
	if err != nil { t.Fatal(err) }
	if moved != 1 || conflicts != 1 { t.Fatalf("moved=%d conflicts=%d, want 1 and 1", moved, conflicts) }
	if data, err := os.ReadFile(filepath.Join(destination, "conflict.txt")); err != nil || string(data) != "current" { t.Fatalf("destination conflict was overwritten: %q, %v", data, err) }
	if data, err := os.ReadFile(filepath.Join(source, "conflict.txt")); err != nil || string(data) != "legacy" { t.Fatalf("legacy conflict was not preserved: %q, %v", data, err) }
	if data, err := os.ReadFile(filepath.Join(destination, "nested", "move.txt")); err != nil || string(data) != "move" { t.Fatalf("non-conflicting file was not moved: %q, %v", data, err) }
}

func TestMoveFileIfMissingDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	source, destination := filepath.Join(root, "old.json"), filepath.Join(root, "config", "new.json")
	if err := os.WriteFile(source, []byte("old"), 0o600); err != nil { t.Fatal(err) }
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(destination, []byte("new"), 0o600); err != nil { t.Fatal(err) }
	moved, conflict, err := MoveFileIfMissing(source, destination)
	if err != nil { t.Fatal(err) }
	if moved || !conflict { t.Fatalf("moved=%t conflict=%t, want false/true", moved, conflict) }
	if data, err := os.ReadFile(source); err != nil || string(data) != "old" { t.Fatalf("legacy file was not preserved: %q, %v", data, err) }
	if data, err := os.ReadFile(destination); err != nil || string(data) != "new" { t.Fatalf("destination file was overwritten: %q, %v", data, err) }
}
