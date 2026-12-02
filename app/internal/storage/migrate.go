package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// MoveDirectoryContents relocates a legacy directory without overwriting any
// destination entry. Existing directories are merged recursively; conflicts
// remain in the source so user data is never discarded.
func MoveDirectoryContents(source, destination string) (moved, conflicts int, err error) {
	source, destination = filepath.Clean(source), filepath.Clean(destination)
	if source == destination { return 0, 0, fmt.Errorf("source and destination are identical: %q", source) }
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) { return 0, 0, nil }
	if err != nil { return 0, 0, fmt.Errorf("inspect legacy directory: %w", err) }
	if !info.IsDir() { return 0, 0, fmt.Errorf("legacy source is not a directory: %q", source) }

	targetInfo, targetErr := os.Lstat(destination)
	if errors.Is(targetErr, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil { return 0, 0, fmt.Errorf("create destination parent: %w", err) }
		if err := os.Rename(source, destination); err != nil { return 0, 0, fmt.Errorf("move legacy directory: %w", err) }
		return 1, 0, nil
	}
	if targetErr != nil { return 0, 0, fmt.Errorf("inspect destination directory: %w", targetErr) }
	if !targetInfo.IsDir() { return 0, 1, nil }

	entries, err := os.ReadDir(source)
	if err != nil { return 0, 0, fmt.Errorf("read legacy directory: %w", err) }
	for _, entry := range entries {
		from, to := filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())
		toInfo, statErr := os.Lstat(to)
		if errors.Is(statErr, os.ErrNotExist) {
			if renameErr := os.Rename(from, to); renameErr != nil { return moved, conflicts, fmt.Errorf("move %q: %w", from, renameErr) }
			moved++
			continue
		}
		if statErr != nil { return moved, conflicts, fmt.Errorf("inspect destination entry %q: %w", to, statErr) }
		if entry.IsDir() && toInfo.IsDir() {
			childMoved, childConflicts, childErr := MoveDirectoryContents(from, to)
			moved += childMoved
			conflicts += childConflicts
			if childErr != nil { return moved, conflicts, childErr }
			continue
		}
		conflicts++
	}
	remaining, err := os.ReadDir(source)
	if err != nil { return moved, conflicts, fmt.Errorf("verify legacy directory: %w", err) }
	if len(remaining) == 0 {
		if err := os.Remove(source); err != nil && !errors.Is(err, os.ErrNotExist) { return moved, conflicts, fmt.Errorf("remove empty legacy directory: %w", err) }
	}
	return moved, conflicts, nil
}

// MoveFileIfMissing moves one legacy file only when the destination is absent.
func MoveFileIfMissing(source, destination string) (moved, conflict bool, err error) {
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) { return false, false, nil }
	if err != nil { return false, false, fmt.Errorf("inspect legacy file: %w", err) }
	if !info.Mode().IsRegular() { return false, false, fmt.Errorf("legacy source is not a regular file: %q", source) }
	if _, err := os.Lstat(destination); err == nil { return false, true, nil } else if !errors.Is(err, os.ErrNotExist) { return false, false, fmt.Errorf("inspect destination file: %w", err) }
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil { return false, false, fmt.Errorf("create destination parent: %w", err) }
	if err := os.Rename(source, destination); err != nil { return false, false, fmt.Errorf("move legacy file: %w", err) }
	return true, false, nil
}
